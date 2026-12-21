package main

import (
	"math"
	"math/rand"
	"testing"
)

func TestGroupedBoundary(t *testing.T) {
	var history []measurement
	for i := 0; i < windowSize; i++ {
		cpu := 60.0
		if i >= 25 {
			cpu = 40
		}
		history = append([]measurement{{Timestamp: int64(i + 1), CPU: cpu, RPS: 111}}, history...)
	}
	result := analyze(measurement{Timestamp: 51, CPU: 30, RPS: 111}, history)
	if result.Anomaly {
		t.Fatalf("30 is exactly two sigma below 50: %+v", result)
	}
}

func TestStrictThreshold(t *testing.T) {
	rng := rand.New(rand.NewSource(27))
	for _, tc := range []struct{ mean, sigma float64 }{{50, 10}, {1e11, 0.125}, {0x1p-600, 0x1p-603}} {
		history := make([]measurement, windowSize)
		for i := range history {
			history[i].RPS = tc.mean + tc.sigma
			if i >= windowSize/2 {
				history[i].RPS = tc.mean - tc.sigma
			}
		}
		for range 8 {
			for _, side := range []float64{-1, 1} {
				edge := tc.mean + side*2*tc.sigma
				inside := math.Nextafter(edge, tc.mean)
				outside := math.Nextafter(edge, math.Inf(int(side)))
				for _, current := range []float64{edge, inside, outside} {
					got := analyze(measurement{RPS: current}, history)
					if got.Anomaly != (current == outside) {
						t.Fatalf("mean=%g sigma=%g rps=%g edge=%g anomaly=%t", tc.mean, tc.sigma, current, edge, got.Anomaly)
					}
				}
			}
			rng.Shuffle(len(history), func(i, j int) { history[i], history[j] = history[j], history[i] })
		}
	}
}

func TestConstantBaseline(t *testing.T) {
	history := make([]measurement, windowSize)
	for i := range history {
		history[i].CPU = 40
	}
	if analyze(measurement{CPU: 40}, history).Anomaly || !analyze(measurement{CPU: math.Nextafter(40, 0)}, history).Anomaly {
		t.Fatal("only a change from the constant CPU baseline should trigger")
	}
}

func TestSynthetic(t *testing.T) {
	const total = 5000
	rng := rand.New(rand.NewSource(42))
	var history []measurement
	var cpuAPE, rpsAPE float64
	var positives, detected, falsePositives int
	for i := 0; i < total+windowSize; i++ {
		// Small oscillations with measurement noise, then alternating CPU/RPS spikes.
		trend := math.Sin(2 * math.Pi * float64(i) / 1200)
		e := measurement{Timestamp: int64(i + 1), CPU: 45 + trend + 2*rng.NormFloat64(), RPS: 800 + 20*trend + 35*rng.NormFloat64()}
		spike := i >= windowSize && (i-windowSize)%100 == 0
		if spike {
			positives++
			if positives%2 == 0 {
				e.CPU += 35
			} else {
				e.RPS += 600
			}
		}
		result := analyze(e, history)
		history = append([]measurement{e}, history...)
		if i < windowSize {
			continue
		}
		history = history[:windowSize]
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
	t.Logf("n=%d after warmup=%d, seed=42; 100%% - MAPE: CPU %.2f%%, RPS %.2f%%", total, windowSize, cpuAccuracy, rpsAccuracy)
	t.Logf("detected %d/%d spikes; false positives %d/%d (%.2f%%)", detected, positives, falsePositives, total-positives, fpr)
	if cpuAccuracy <= 70 || rpsAccuracy <= 70 || fpr >= 10 || detected != positives {
		t.Fatal("forecast or anomaly detection missed its target")
	}
}
