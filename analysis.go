package main

import (
	"context"
	"encoding/json"
	"math"
)

const window = 50

type event struct {
	Timestamp int64   `json:"timestamp"`
	CPU       float64 `json:"cpu"`
	RPS       float64 `json:"rps"`
}

type analysis struct {
	event
	ForecastCPU float64 `json:"forecast_cpu"`
	ForecastRPS float64 `json:"forecast_rps"`
	Samples     int     `json:"samples"`
	Anomaly     bool    `json:"anomaly"`
}

// Welford's update avoids subtracting two nearly equal squared means.
type moments struct {
	mean, m2 float64
}

func (m *moments) add(value float64, n int) {
	delta := value - m.mean
	m.mean += delta / float64(n)
	m.m2 += delta * (value - m.mean)
}

func (m moments) unusual(value float64) bool {
	// Equivalent to |z| > 2. A change from a constant baseline also triggers.
	return math.Abs(value-m.mean) > 2*math.Sqrt(m.m2/window)
}

// Redis returns the current event first. Only earlier samples may predict it.
func analyze(rows []string) (analysis, error) {
	var result analysis
	if err := json.Unmarshal([]byte(rows[0]), &result.event); err != nil {
		return result, err
	}
	var cpu, rps moments
	for i, row := range rows[1:] {
		var previous event
		if err := json.Unmarshal([]byte(row), &previous); err != nil {
			return result, err
		}
		cpu.add(previous.CPU, i+1)
		rps.add(previous.RPS, i+1)
	}
	result.Samples = len(rows) - 1
	result.ForecastCPU, result.ForecastRPS = cpu.mean, rps.mean
	result.Anomaly = result.Samples == window && (cpu.unusual(result.CPU) || rps.unusual(result.RPS))
	return result, nil
}

type job struct {
	rows  []string
	reply chan outcome
}

type outcome struct {
	result analysis
	err    error
}

func worker(jobs <-chan job) {
	for task := range jobs {
		result, err := analyze(task.rows)
		task.reply <- outcome{result, err}
	}
}

func (s *service) compute(ctx context.Context, rows []string) (analysis, error) {
	// Buffered reply lets a worker finish even if the caller disconnects.
	task := job{rows, make(chan outcome, 1)}
	select {
	case s.jobs <- task:
	case <-ctx.Done():
		return analysis{}, ctx.Err()
	}
	select {
	case answer := <-task.reply:
		return answer.result, answer.err
	case <-ctx.Done():
		return analysis{}, ctx.Err()
	}
}
