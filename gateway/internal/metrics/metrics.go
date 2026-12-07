package metrics

import (
	"bufio"
	"errors"
	"github.com/go-chi/chi/v5"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	registry = prometheus.NewRegistry()

	RequestsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "fluxrt_gateway_requests_total",
			Help: "Total HTTP requests handled, partitioned by method/path/status.",
		},
		[]string{"method", "path", "status"},
	)

	RequestDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "fluxrt_gateway_request_duration_seconds",
			Help:    "Request latency in seconds.",
			Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
		},
		[]string{"method", "path", "status"},
	)

	ChatRequestsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "fluxrt_gateway_chat_requests_total",
			Help: "Chat completion requests partitioned by provider/model/status.",
		},
		[]string{"provider", "model", "status"},
	)

	ChatTokensTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "fluxrt_gateway_chat_tokens_total",
			Help: "Tokens consumed by chat completions.",
		},
		[]string{"provider", "model", "kind"},
	)

	UsageEventsDropped = prometheus.NewCounter(
		prometheus.CounterOpts{
			Name: "fluxrt_gateway_usage_events_dropped_total",
			Help: "usage_event records dropped due to recorder queue overflow.",
		},
	)

	QuotaBlocks = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "fluxrt_gateway_quota_blocks_total",
			Help: "Quota-blocked requests partitioned by metric/window.",
		},
		[]string{"metric", "window"},
	)

	// SafegoPanics counts recovered panics inside background
	// goroutines wrapped by the safego package. A non-zero value on
	// any worker is a bug to investigate — the process kept running
	// (which is what we want), but something panicked that
	// shouldn't have.
	SafegoPanics = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "fluxrt_gateway_safego_panics_total",
			Help: "Background goroutine panics recovered by safego, partitioned by worker name.",
		},
		[]string{"worker"},
	)

	// StreamTruncatedTotal counts SSE responses where the upstream
	// connection closed before emitting a terminal finish_reason. This
	// is the silent-data-loss case in streaming: without this metric
	// you can't tell apart "model finished cleanly" from "upstream
	// died mid-response, client got half a reply".
	StreamTruncatedTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "fluxrt_gateway_stream_truncated_total",
			Help: "Streaming responses cut off before finish_reason, partitioned by provider/model.",
		},
		[]string{"provider", "model"},
	)

	PriceCheckModels = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "fluxrt_gateway_price_check_models",
			Help: "Models by the result of the last check of their prices against the public price catalogs.",
		},
		[]string{"status"},
	)
	CacheDiscountMissing = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "fluxrt_gateway_cache_discount_missing_total",
			Help: "Chat completions billed with zero cache tokens on a model configured with non-zero cache pricing, partitioned by provider/model.",
		},
		[]string{"provider", "model"},
	)
)

func init() {
	registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		RequestsTotal,
		RequestDuration,
		ChatRequestsTotal,
		ChatTokensTotal,
		UsageEventsDropped,
		QuotaBlocks,
		SafegoPanics,
		StreamTruncatedTotal,
		CacheDiscountMissing,
		PriceCheckModels,
	)
}

func Handler() http.Handler {
	return promhttp.HandlerFor(registry, promhttp.HandlerOpts{Registry: registry})
}

// Register attaches additional collectors to the gateway's shared
// Prometheus registry. Used by sub-packages (e.g. messagenorm) that
// own their own counter declarations but want them exposed on the
// same /metrics endpoint without duplicating registry plumbing.
// Panics on duplicate registration — we want that surfaced loudly at
// boot, not silently swallowed.
func Register(cs ...prometheus.Collector) {
	for _, c := range cs {
		registry.MustRegister(c)
	}
}

type responseRecorder struct {
	http.ResponseWriter
	status int
	size   int
}

func (rr *responseRecorder) WriteHeader(code int) {
	rr.status = code
	rr.ResponseWriter.WriteHeader(code)
}

func (rr *responseRecorder) Write(b []byte) (int, error) {
	if rr.status == 0 {
		rr.status = http.StatusOK
	}
	n, err := rr.ResponseWriter.Write(b)
	rr.size += n
	return n, err
}

func (rr *responseRecorder) Flush() {
	if f, ok := rr.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (rr *responseRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := rr.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, errors.New("metrics: ResponseWriter does not support hijacking")
}

func HTTPMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &responseRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		dur := time.Since(start).Seconds()
		status := strconv.Itoa(rec.status)
		method, path := methodLabel(r.Method), routeLabel(r)
		RequestsTotal.WithLabelValues(method, path, status).Inc()
		RequestDuration.WithLabelValues(method, path, status).Observe(dur)
	})
}

// routeLabel is the route pattern the request matched, never the raw path:
// a caller must not be able to create a metric series per URL it invents.
func routeLabel(r *http.Request) string {
	if rc := chi.RouteContext(r.Context()); rc != nil {
		if p := rc.RoutePattern(); p != "" {
			return p
		}
	}
	return "unmatched"
}

func methodLabel(m string) string {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodOptions:
		return m
	}
	return "OTHER"
}
