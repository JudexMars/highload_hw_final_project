package main

import (
	"context"
	"encoding/json"
)

// Redis returns the current measurement first.
func decodeAndAnalyze(encodedEvents []string) (analysisResult, error) {
	var samples [windowSize + 1]measurement
	for i, encoded := range encodedEvents {
		if err := json.Unmarshal([]byte(encoded), &samples[i]); err != nil {
			return analysisResult{}, err
		}
	}
	return analyze(samples[0], samples[1:len(encodedEvents)]), nil
}

type analysisJob struct {
	encodedEvents []string
	reply         chan analysisOutcome
}

type analysisOutcome struct {
	result analysisResult
	err    error
}

func analysisWorker(jobs <-chan analysisJob) {
	for task := range jobs {
		result, err := decodeAndAnalyze(task.encodedEvents)
		task.reply <- analysisOutcome{result, err}
	}
}

func (s *analyzer) compute(ctx context.Context, encodedEvents []string) (analysisResult, error) {
	// Buffered reply lets the worker finish even if the caller disconnects.
	task := analysisJob{encodedEvents, make(chan analysisOutcome, 1)}
	select {
	case s.jobs <- task:
	case <-ctx.Done():
		return analysisResult{}, ctx.Err()
	}
	select {
	case answer := <-task.reply:
		return answer.result, answer.err
	case <-ctx.Done():
		return analysisResult{}, ctx.Err()
	}
}
