package messagenorm

import (
	"github.com/fluxrt/fluxrt/gateway/internal/metrics"
	"github.com/prometheus/client_golang/prometheus"
)

// Prometheus metrics exported by the normaliser. All counters are
// pre-declared so the hot path performs a single CounterVec.WithLabelValues
// (~30 ns) without map allocations.
//
// Names follow the fluxrt_gateway_normalizer_* prefix to align with
// the rest of the gateway metric namespace. Cardinality is bounded:
// rule names are a closed set (< 100), provider IDs are a closed enum.
//
// Registration mirrors the pattern used by internal/metrics — counters
// declared as package-level vars, registered in init() against the
// gateway's shared registry so they appear on /metrics automatically.

var (
	applyTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "fluxrt_gateway_normalizer_apply_total",
		Help: "Number of times a normalisation rule mutated a request.",
	}, []string{"rule", "provider"})

	rulePanics = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "fluxrt_gateway_normalizer_rule_panics_total",
		Help: "Panics caught inside rule.Apply. Should be 0 in steady state.",
	}, []string{"rule"})

	slowPath = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "fluxrt_gateway_normalizer_slow_path_total",
		Help: "Normalize() calls that took more than 100 microseconds.",
	}, []string{"provider"})

	applyLatency = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "fluxrt_gateway_normalizer_apply_seconds",
		Help: "End-to-end time spent inside messagenorm.Normalize().",
		Buckets: []float64{
			0.0000001, // 100 ns
			0.0000002, // 200 ns
			0.0000005, // 500 ns
			0.000001,  // 1 µs
			0.000002,  // 2 µs
			0.000005,  // 5 µs
			0.00001,   // 10 µs
			0.00005,   // 50 µs
			0.0001,    // 100 µs (sentinel)
			0.001,     // 1 ms (pathological)
		},
	}, []string{"provider"})

	validationRejects = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "fluxrt_gateway_provider_validation_rejects_total",
		Help: "Upstream 400 responses matching a wire-format error pattern.",
	}, []string{"provider", "pattern"})
)

func init() {
	metrics.Register(applyTotal, rulePanics, slowPath, applyLatency, validationRejects)
}

// observeApply bumps the per-rule counter. Inlinable on the hot path
// (single labelled counter lookup).
func observeApply(rule string, prov ProviderID) {
	applyTotal.WithLabelValues(rule, prov.String()).Inc()
}
