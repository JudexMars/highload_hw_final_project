package main

import (
	"encoding/json"
	"math"
	"math/rand"
	"testing"
)

func TestStrictThreshold(t *testing.T) {
	// Half 40, half 60: mean=50, population sigma=10.
	baseline := moments{}
	for n := 1; n <= window; n++ {
		baseline.add(float64(40+20*(n%2)), n)
	}
	if baseline.unusual(70) || baseline.unusual(30) || !baseline.unusual(70.01) || !baseline.unusual(29.99) {
		t.Fatalf("expected a strict, two-sided threshold, got %+v", baseline)
	}
}

func TestSynthetic(t *testing.T) {
	const total = 5000
	rng := rand.New(rand.NewSource(42))
	var rows []string
	var cpuAPE, rpsAPE float64
	var positives, detected, falsePositives int
	for i := 0; i < total+window; i++ {
		// Small oscillations with measurement noise, then alternating CPU/RPS spikes.
		trend := math.Sin(2 * math.Pi * float64(i) / 1200)
		e := event{Timestamp: int64(i + 1), CPU: 45 + trend + 2*rng.NormFloat64(), RPS: 800 + 20*trend + 35*rng.NormFloat64()}
		spike := i >= window && (i-window)%100 == 0
		if spike {
			positives++
			if positives%2 == 0 {
				e.CPU += 35
			} else {
				e.RPS += 600
			}
		}
		data, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		rows = append([]string{string(data)}, rows...)
		if i < window {
			continue
		}
		result, err := analyze(rows)
		if err != nil {
			t.Fatal(err)
		}
		rows = rows[:window]
		cpuAPE += math.Abs(e.CPU-result.ForecastCPU) / e.CPU
		rpsAPE += math.Abs(e.RPS-result.ForecastRPS) / e.RPS
		if result.Anomaly {
			if spike {
				detected++
			} else {
				falsePositives++
			}
		}
	}
	cpuAccuracy := 100 * (1 - cpuAPE/total)
	rpsAccuracy := 100 * (1 - rpsAPE/total)
	fpr := 100 * float64(falsePositives) / float64(total-positives)
	t.Logf("n=%d after warmup=%d, seed=42; 100%% - MAPE: CPU %.2f%%, RPS %.2f%%", total, window, cpuAccuracy, rpsAccuracy)
	t.Logf("detected %d/%d spikes; false positives %d/%d (%.2f%%)", detected, positives, falsePositives, total-positives, fpr)
	if cpuAccuracy <= 70 || rpsAccuracy <= 70 || fpr >= 10 || detected != positives {
		t.Fatal("forecast or anomaly detection missed its target")
	}
}
