package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

const (
	postDurationCount = `analyze_duration_seconds_count{method="POST"}`
	getDurationCount  = `analyze_duration_seconds_count{method="GET"}`
	anomalyCount      = "analyze_anomalies_total"
	postOK            = `analyze_requests_total{code="200",method="POST"}`
	getOK             = `analyze_requests_total{code="200",method="GET"}`
	postFailed        = `analyze_requests_total{code="503",method="POST"}`
	getFailed         = `analyze_requests_total{code="503",method="GET"}`
	redisStatus       = "analyze_redis_up"
	cacheHits         = `analyze_cache_total{result="HIT"}`
	cacheMisses       = `analyze_cache_total{result="MISS"}`
	cacheBypasses     = `analyze_cache_total{result="BYPASS"}`
)

// Capture the first scrape before any test has changed process-wide metrics.
var initialMetrics map[string]float64

func TestMain(m *testing.M) {
	initialMetrics = scrape((&analyzer{}).routes())
	m.Run()
}

func scrape(h http.Handler) map[string]float64 {
	metrics := make(map[string]float64)
	res := request(h, "GET", "/metrics", "")
	for _, line := range strings.Split(res.Body.String(), "\n") {
		name, text, ok := strings.Cut(line, " ")
		if !ok || !strings.HasPrefix(name, "analyze_") {
			continue
		}
		if value, err := strconv.ParseFloat(text, 64); err == nil {
			metrics[name] = value
		}
	}
	return metrics
}

func checkMetrics(t *testing.T, got, want map[string]float64) {
	t.Helper()
	for name, value := range want {
		if actual, ok := got[name]; !ok || actual != value {
			t.Errorf("%s: got %g (present=%t), want %g", name, actual, ok, value)
		}
	}
}

func TestInitialMetrics(t *testing.T) {
	checkMetrics(t, initialMetrics, map[string]float64{
		postOK: 0, getOK: 0, anomalyCount: 0, cacheHits: 0, cacheMisses: 0, cacheBypasses: 0,
		getDurationCount:  0,
		postDurationCount: 0,
	})
	if _, ok := initialMetrics[redisStatus]; ok {
		t.Fatal("Redis status reported before first PING")
	}
}

func TestRedisUnavailableAndRecovery(t *testing.T) {
	db := miniredis.RunT(t)
	server := replica(t, db.Addr())
	go analysisWorker(server.jobs)
	h := server.routes()
	requireStatus := func(method, path, body string, want int) {
		t.Helper()
		if res := request(h, method, path, body); res.Code != want {
			t.Fatalf("%s %s: got %d %s, want %d", method, path, res.Code, res.Body, want)
		}
	}
	requireStatus("GET", "/readyz", "", 200)
	submit(t, h, 1, 55, 120)
	requireStatus("GET", "/analyze", "", 200)
	before := scrape(h)
	checkMetrics(t, before, map[string]float64{redisStatus: 1})
	db.Close()
	requireStatus("GET", "/readyz", "", 503)
	requireStatus("GET", "/healthz", "", 200)
	requireStatus("GET", "/analyze", "", 503)
	requireStatus("GET", "/analyze?cache=off", "", 503)
	requireStatus("POST", "/analyze", `{"timestamp":2,"cpu":90,"rps":800}`, 503)
	checkMetrics(t, scrape(h), map[string]float64{
		redisStatus: 0, postFailed: before[postFailed] + 1, getFailed: before[getFailed] + 2,
		postOK: before[postOK], getOK: before[getOK], anomalyCount: before[anomalyCount],
		cacheMisses: before[cacheMisses], cacheHits: before[cacheHits], cacheBypasses: before[cacheBypasses],
	})
	if err := db.Restart(); err != nil {
		t.Fatal(err)
	}
	requireStatus("GET", "/readyz", "", 200)
	recovered := submit(t, h, 3, 95, 900)
	if recovered.Samples != 1 || recovered.ForecastCPU != 55 || recovered.ForecastRPS != 120 {
		t.Fatalf("unexpected recovered history: %+v", recovered)
	}
	requireStatus("GET", "/analyze", "", 200)
	checkMetrics(t, scrape(h), map[string]float64{redisStatus: 1, postOK: before[postOK] + 1, getOK: before[getOK] + 1})
}

func TestPostInterruptedAfterAppend(t *testing.T) {
	for _, reason := range []string{"cancel", "worker failure"} {
		t.Run(reason, func(t *testing.T) {
			db := miniredis.RunT(t)
			active, paused := replica(t, db.Addr()), replica(t, db.Addr())
			go analysisWorker(active.jobs)
			h := active.routes()
			for i := 1; i <= windowSize; i++ {
				submit(t, h, i, 40, 120)
			}
			before := scrape(h)
			// Hold the worker between the atomic append and the analysis result.
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			input := httptest.NewRequestWithContext(ctx, "POST", "/analyze", strings.NewReader(`{"timestamp":51,"cpu":75,"rps":900}`))
			response := httptest.NewRecorder()
			done := make(chan struct{})
			go func() { paused.routes().ServeHTTP(response, input); close(done) }()
			select {
			case task := <-paused.jobs:
				if reason == "cancel" {
					cancel()
				} else {
					task.reply <- analysisOutcome{err: fmt.Errorf("analysis failed")}
				}
			case <-time.After(3 * time.Second):
				t.Fatal("POST did not reach analysis after append")
			}
			<-done
			if response.Code != 503 {
				t.Fatalf("interrupted POST: %d %s", response.Code, response.Body)
			}
			checkMetrics(t, scrape(h), map[string]float64{postOK: before[postOK], postFailed: before[postFailed] + 1, anomalyCount: before[anomalyCount]})
			// Redis retained the outlier, but reading it must never count a POST.
			for _, path := range []string{"/analyze", "/analyze", "/analyze?cache=off"} {
				res := request(h, "GET", path, "")
				var got analysisResult
				if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &got) != nil || got.Timestamp != 51 || !got.Anomaly {
					t.Fatalf("expected the recorded outlier, got %d %s", res.Code, res.Body)
				}
			}
			checkMetrics(t, scrape(h), map[string]float64{
				anomalyCount: before[anomalyCount], getOK: before[getOK] + 3, cacheMisses: before[cacheMisses] + 1,
				cacheHits: before[cacheHits] + 1, cacheBypasses: before[cacheBypasses] + 1,
			})
			// Both CPU and RPS spike. Count this successful POST only once.
			if got := submit(t, h, 52, 96, 1200); !got.Anomaly {
				t.Fatal(got)
			}
			checkMetrics(t, scrape(h), map[string]float64{postOK: before[postOK] + 1, anomalyCount: before[anomalyCount] + 1})
		})
	}
}
