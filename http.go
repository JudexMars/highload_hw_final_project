package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func (s *analyzer) handleAnalyze(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	code := http.StatusOK
	defer func() { observeRequest(r.Method, code, start) }()
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	var payload []byte
	var err error
	var cacheState string
	var result analysisResult
	if r.Method == http.MethodPost {
		input := measurement{CPU: -1, RPS: -1}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF ||
			input.Timestamp <= 0 || input.CPU < 0 || input.CPU > 100 || input.RPS < 0 || input.RPS > 1e12 {
			code = http.StatusBadRequest
			http.Error(w, "expected timestamp > 0, cpu in [0,100], rps in [0,1e12]", code)
			return
		}
		result, err = s.record(ctx, input)
		if err == nil {
			payload, err = json.Marshal(result)
		}
	} else {
		bypassCache := r.URL.RawQuery != "" && r.URL.Query().Get("cache") == "off"
		payload, cacheState, err = s.latest(ctx, bypassCache)
	}
	if err == nil {
		err = ctx.Err()
	}
	if errors.Is(err, errEmpty) {
		code = http.StatusNotFound
		http.Error(w, err.Error(), code)
		return
	}
	if err != nil {
		code = http.StatusServiceUnavailable
		log.Printf("%s /analyze unavailable: %v", r.Method, err)
		http.Error(w, "analysis unavailable", code)
		return
	}
	if r.Method == http.MethodPost {
		if result.Anomaly {
			anomalies.Inc()
		}
	} else {
		w.Header().Set("X-Cache", cacheState)
		cache.WithLabelValues(cacheState).Inc()
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(payload)
}

func (s *analyzer) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /analyze", s.handleAnalyze)
	mux.HandleFunc("GET /analyze", s.handleAnalyze)
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if s.redisClient.Ping(ctx).Err() != nil {
			redisUp.WithLabelValues().Set(0)
			http.Error(w, "Redis unavailable", http.StatusServiceUnavailable)
			return
		}
		redisUp.WithLabelValues().Set(1)
	})
	return mux
}
