package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func replica(t *testing.T, addr string) *analyzer {
	t.Helper()
	db := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1, DialerRetries: 1, ContextTimeoutEnabled: true})
	s := &analyzer{redisClient: db, jobs: make(chan analysisJob)}
	t.Cleanup(func() { close(s.jobs); db.Close() })
	return s
}

// While the history is shorter than the window, Samples is the insertion
// index. Reconstruct that order rather than assuming an HTTP completion order.
func TestSimultaneousWriters(t *testing.T) {
	db := miniredis.RunT(t)
	replicas := []*analyzer{replica(t, db.Addr()), replica(t, db.Addr())}
	for _, s := range replicas {
		go analysisWorker(s.jobs)
	}
	const writers = 24
	answers := make(chan analysisOutcome, writers)
	for id := 1; id <= writers; id++ {
		go func() {
			e := measurement{Timestamp: int64(id), CPU: float64(id), RPS: float64(id * id)}
			got, err := replicas[id%2].record(context.Background(), e)
			if err == nil && got.measurement != e {
				err = fmt.Errorf("wrote %+v, received %+v", e, got.measurement)
			}
			answers <- analysisOutcome{got, err}
		}()
	}
	var ordered [writers]analysisResult
	for range writers {
		answer := <-answers
		if answer.err != nil {
			t.Error(answer.err)
			continue
		}
		index := answer.result.Samples
		if index >= writers || ordered[index].Timestamp != 0 {
			t.Errorf("unexpected position %d", index)
			continue
		}
		ordered[index] = answer.result
	}
	var cpuSum, rpsSum float64
	for i, value := range ordered {
		if value.Timestamp == 0 || math.Abs(value.ForecastCPU*float64(i)-cpuSum) > 1e-8 ||
			math.Abs(value.ForecastRPS*float64(i)-rpsSum) > 1e-8 {
			t.Fatalf("snapshot %d: %+v, expected sums CPU=%g RPS=%g", i, value, cpuSum, rpsSum)
		}
		cpuSum += value.CPU
		rpsSum += value.RPS
	}
}

func request(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(method, path, strings.NewReader(body)))
	return response
}

func submit(t *testing.T, h http.Handler, timestamp, cpu, rps int) analysisResult {
	t.Helper()
	body := fmt.Sprintf(`{"timestamp":%d,"cpu":%d,"rps":%d}`, timestamp, cpu, rps)
	response := request(h, "POST", "/analyze", body)
	var result analysisResult
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil {
		t.Fatalf("POST %s: %d %s", body, response.Code, response.Body)
	}
	if result.Timestamp != int64(timestamp) || result.CPU != float64(cpu) || result.RPS != float64(rps) {
		t.Fatalf("POST %s returned another measurement: %+v", body, result)
	}
	return result
}

func TestWindowAndCacheAcrossReplicas(t *testing.T) {
	db := miniredis.RunT(t)
	first, second := replica(t, db.Addr()), replica(t, db.Addr())
	go analysisWorker(first.jobs)
	go analysisWorker(second.jobs)
	write, read := first.routes(), second.routes()
	if res := request(read, "GET", "/analyze", ""); res.Code != 404 {
		t.Fatal(res.Code)
	}
	for _, bad := range []string{
		`{}`, `{"timestamp":1,"cpu":null,"rps":10}`, `{"timestamp":1,"rps":10}`,
		`{"timestamp":1,"cpu":101,"rps":10}`, `{"timestamp":1,"cpu":10,"rps":-1}`,
		`{"timestamp":1,"cpu":0,"rps":0}{}`, `{"timestamp":1,"cpu":0,"rps":0,"other":2}`,
	} {
		if res := request(write, "POST", "/analyze", bad); res.Code != 400 {
			t.Fatalf("invalid %s returned %d", bad, res.Code)
		}
	}
	// The outlier must expire before the next prediction.
	if result := submit(t, write, 1, 95, 9000); result.Samples != 0 || result.Anomaly {
		t.Fatal(result)
	}
	for i := 0; i < windowSize; i++ {
		result := submit(t, write, i+2, 40+i%2, 200+i)
		if result.Samples != i+1 || result.Anomaly {
			t.Fatal(result)
		}
	}
	before := scrape(read)
	latest := submit(t, write, 52, 40, 1200)
	if latest.Samples != 50 || latest.ForecastCPU != 40.5 || latest.ForecastRPS != 224.5 || !latest.Anomaly {
		t.Fatalf("expected CPU=40.5 RPS=224.5 with RPS anomaly, got %+v", latest)
	}
	check := func(path, state string) {
		t.Helper()
		res := request(read, "GET", path, "")
		var got analysisResult
		if res.Code != 200 || res.Header().Get("X-Cache") != state || json.Unmarshal(res.Body.Bytes(), &got) != nil || got != latest {
			t.Fatalf("expected %s %+v, got %d %v %s", state, latest, res.Code, res.Header(), res.Body)
		}
	}
	check("/analyze", "MISS")
	check("/analyze", "HIT")
	check("/analyze?cache=off", "BYPASS")
	db.FastForward(61 * time.Second)
	check("/analyze", "MISS")
	checkMetrics(t, scrape(read), map[string]float64{
		anomalyCount: before[anomalyCount] + 1, postOK: before[postOK] + 1, getOK: before[getOK] + 4,
		cacheHits: before[cacheHits] + 1, cacheMisses: before[cacheMisses] + 2, cacheBypasses: before[cacheBypasses] + 1,
		postDurationCount: before[postDurationCount] + 1, getDurationCount: before[getDurationCount] + 4,
	})
	latest = submit(t, write, 53, 95, 230)
	if !latest.Anomaly || math.Abs(latest.ForecastRPS-244.5) > 1e-8 {
		t.Fatal(latest)
	}
	check("/analyze", "MISS")
	checkMetrics(t, scrape(read), map[string]float64{anomalyCount: before[anomalyCount] + 2, postOK: before[postOK] + 2})
}

// Pause a cache fill after LRANGE, then let a different replica write a new measurement.
func TestConcurrentCacheFill(t *testing.T) {
	db := miniredis.RunT(t)
	reader, writer := replica(t, db.Addr()), replica(t, db.Addr())
	go analysisWorker(writer.jobs)
	h := writer.routes()
	submit(t, h, 1, 0, 0)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- request(reader.routes(), "GET", "/analyze", "") }()
	select {
	case task := <-reader.jobs:
		expected := submit(t, h, 2, 70, 900)
		result, err := decodeAndAnalyze(task.encodedEvents)
		task.reply <- analysisOutcome{result, err}
		if res := <-done; res.Code != 200 {
			t.Fatal(res.Code, res.Body)
		}
		var got analysisResult
		res := request(h, "GET", "/analyze", "")
		if json.Unmarshal(res.Body.Bytes(), &got) != nil || got != expected {
			t.Fatalf("stale cache %s", res.Body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("did not get snapshot")
	}
}
