package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"
)

var (
	requests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "analyze_requests_total", Help: "Completed analysis requests.",
	}, []string{"method", "code"})
	duration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name: "analyze_duration_seconds", Help: "Time to process an analysis request.",
		Buckets: []float64{0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2},
	}, []string{"method"})
	anomalies = promauto.NewCounter(prometheus.CounterOpts{
		Name: "analyze_anomalies_total", Help: "Submitted events outside the two sigma band.",
	})
	cache = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "analyze_cache_total", Help: "Successful reads by cache outcome.",
	}, []string{"result"})
)

func (s *service) handle(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	code := http.StatusOK
	defer func() {
		requests.WithLabelValues(r.Method, strconv.Itoa(code)).Inc()
		duration.WithLabelValues(r.Method).Observe(time.Since(start).Seconds())
	}()
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	var payload []byte
	var err error
	if r.Method == http.MethodPost {
		input := event{CPU: -1, RPS: -1}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF ||
			input.Timestamp <= 0 || input.CPU < 0 || input.CPU > 100 || input.RPS < 0 || input.RPS > 1e12 {
			code = http.StatusBadRequest
			http.Error(w, "expected timestamp > 0, cpu in [0,100], rps in [0,1e12]", code)
			return
		}
		var result analysis
		result, err = s.record(ctx, input)
		if err == nil {
			if result.Anomaly {
				anomalies.Inc()
			}
			payload, err = json.Marshal(result)
		}
	} else {
		var state string
		payload, state, err = s.latest(ctx, r.URL.Query().Get("cache") == "off")
		if err == nil {
			w.Header().Set("X-Cache", state)
			cache.WithLabelValues(state).Inc()
		}
	}
	if errors.Is(err, errEmpty) {
		code = http.StatusNotFound
		http.Error(w, err.Error(), code)
		return
	}
	if err != nil {
		code = http.StatusServiceUnavailable
		log.Printf("analysis unavailable: %v", err)
		http.Error(w, "analysis unavailable", code)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(payload)
}

func (s *service) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /analyze", s.handle)
	mux.HandleFunc("GET /analyze", s.handle)
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if s.db.Ping(ctx).Err() != nil {
			http.Error(w, "Redis unavailable", http.StatusServiceUnavailable)
		}
	})
	return mux
}

func main() {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "localhost:6379"
	}
	// A timed-out append may already have run. Never replay it automatically.
	db := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1, DialerRetries: 1, ContextTimeoutEnabled: true})
	defer db.Close()
	s := service{db: db, jobs: make(chan job)}
	for range runtime.GOMAXPROCS(0) {
		go worker(s.jobs)
	}

	server := &http.Server{Addr: ":8080", Handler: s.routes(), ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: time.Minute}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	go func() { log.Print(http.ListenAndServe(":6060", nil)) }()
	go func() {
		if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	drain, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := server.Shutdown(drain); err != nil {
		log.Print(err)
	}
}
