package main

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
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
		Name: "analyze_anomalies_total", Help: "Successful POST analyses outside the two sigma band.",
	})
	cache = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "analyze_cache_total", Help: "Successful reads by cache outcome.",
	}, []string{"result"})
	// No sample before the first readiness probe: Redis status is unknown.
	redisUp = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "analyze_redis_up", Help: "Whether the most recent readiness PING succeeded.",
	}, nil)
)

// Export zeroes before the first request, including rarely used cache paths.
func init() {
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		requests.WithLabelValues(method, "200")
		duration.WithLabelValues(method)
	}
	for _, state := range []string{"HIT", "MISS", "BYPASS"} {
		cache.WithLabelValues(state)
	}
}

func observeRequest(method string, code int, start time.Time) {
	requests.WithLabelValues(method, strconv.Itoa(code)).Inc()
	duration.WithLabelValues(method).Observe(time.Since(start).Seconds())
}
