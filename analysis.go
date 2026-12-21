package main

import (
	"math"
	"math/big"
)

const windowSize = 50

type measurement struct {
	Timestamp int64   `json:"timestamp"`
	CPU       float64 `json:"cpu"`
	RPS       float64 `json:"rps"`
}

type analysisResult struct {
	measurement
	ForecastCPU float64 `json:"forecast_cpu"`
	ForecastRPS float64 `json:"forecast_rps"`
	Samples     int     `json:"samples"`
	Anomaly     bool    `json:"anomaly"`
}

// Welford's update avoids subtracting two nearly equal squared means.
type moments struct {
	mean, m2 float64
	varying  bool
}

func (m *moments) add(value float64, n int) {
	delta := value - m.mean
	if n > 1 && delta != 0 {
		m.varying = true
	}
	m.mean += delta / float64(n)
	m.m2 += delta * (value - m.mean)
}

func (m moments) isAnomaly(current float64, history []measurement, field func(measurement) float64) bool {
	if !m.varying {
		return current != m.mean
	}
	distance := math.Abs(current - m.mean)
	limit := 2 * math.Sqrt(m.m2/windowSize)
	// Near the boundary, rounding in either the mean or the variance can
	// change the sign. Use a relative guard, never a fixed decision margin.
	const epsilon = 0x1p-52
	guard := 4 * windowSize * epsilon * math.Max(current, m.mean)
	if m.m2 >= 0x1p-1022 && math.Abs(distance-limit) > guard {
		return distance > limit
	}

	return exactAnomaly(current, history, field)
}

// Resolve ties and underflow exactly for the supplied float64 samples.
// |x-mean| > 2 sigma iff (n*x-sum)^2 > 4*(n*sumSquares-sum^2).
func exactAnomaly(current float64, history []measurement, field func(measurement) float64) bool {
	var sum, sumSquares, value, square big.Rat
	for _, sample := range history {
		value.SetFloat64(field(sample))
		sum.Add(&sum, &value)
		sumSquares.Add(&sumSquares, square.Mul(&value, &value))
	}
	n := big.NewRat(int64(len(history)), 1)
	value.SetFloat64(current)
	value.Mul(&value, n).Sub(&value, &sum)
	square.Mul(&value, &value)
	sum.Mul(&sum, &sum)
	sumSquares.Mul(&sumSquares, n).Sub(&sumSquares, &sum)
	return square.Cmp(sumSquares.Mul(&sumSquares, big.NewRat(4, 1))) > 0
}

// Only the preceding samples predict the current measurement.
func analyze(current measurement, history []measurement) analysisResult {
	var cpu, rps moments
	for i, previous := range history {
		cpu.add(previous.CPU, i+1)
		rps.add(previous.RPS, i+1)
	}
	result := analysisResult{measurement: current, Samples: len(history), ForecastCPU: cpu.mean, ForecastRPS: rps.mean}
	if result.Samples == windowSize {
		result.Anomaly = cpu.isAnomaly(current.CPU, history, func(m measurement) float64 { return m.CPU }) ||
			rps.isAnomaly(current.RPS, history, func(m measurement) float64 { return m.RPS })
	}
	return result
}
