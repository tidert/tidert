package bifrost

import (
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	schemas "github.com/maximhq/bifrost/core/schemas"
)

const auditStartCtxKey ctxKey = 100

type AuditPlugin struct {
	logger  *slog.Logger
	enabled atomic.Bool
}

func NewAuditPlugin(logger *slog.Logger, enabled bool) *AuditPlugin {
	if logger == nil {
		logger = slog.Default()
	}
	p := &AuditPlugin{logger: logger}
	p.enabled.Store(enabled)
	return p
}

func (p *AuditPlugin) GetName() string   { return "fluxrt.audit" }
func (p *AuditPlugin) Cleanup() error    { return nil }
func (p *AuditPlugin) SetEnabled(b bool) { p.enabled.Store(b) }

// PreRequestHook: audit doesn't make routing decisions, so this is a no-op
// per the interface's own contract ("plugins that don't participate in
// routing should return nil").
func (p *AuditPlugin) PreRequestHook(ctx *schemas.BifrostContext, req *schemas.BifrostRequest) error {
	return nil
}

func (p *AuditPlugin) PreLLMHook(ctx *schemas.BifrostContext, req *schemas.BifrostRequest) (*schemas.BifrostRequest, *schemas.LLMPluginShortCircuit, error) {
	if !p.enabled.Load() {
		return req, nil, nil
	}
	ctx.SetValue(auditStartCtxKey, time.Now())
	return req, nil, nil
}

func (p *AuditPlugin) PostLLMHook(ctx *schemas.BifrostContext, resp *schemas.BifrostResponse, bifrostErr *schemas.BifrostError) (*schemas.BifrostResponse, *schemas.BifrostError, error) {
	if !p.enabled.Load() {
		return resp, bifrostErr, nil
	}
	v := ctx.Value(auditStartCtxKey)
	start, _ := v.(time.Time)
	var latencyMs int64
	if !start.IsZero() {
		latencyMs = time.Since(start).Milliseconds()
	}
	success := bifrostErr == nil
	provider := ""
	model := ""
	if resp != nil && resp.ChatResponse != nil {
		model = resp.ChatResponse.Model
		_ = provider
	}
	attrs := []any{
		slog.String("event", "llm.call"),
		slog.Int64("latency_ms", latencyMs),
		slog.Bool("success", success),
		slog.String("model", model),
	}
	if !success && bifrostErr.Error != nil {
		attrs = append(attrs, slog.String("err", bifrostErr.Error.Message))
	}
	p.logger.Info("llm.call", attrs...)
	return resp, bifrostErr, nil
}

type MetricsPlugin struct {
	perProvider sync.Map

	totalRequests  atomic.Uint64
	totalErrors    atomic.Uint64
	totalLatencyNs atomic.Int64
}

type providerMetrics struct {
	requests       atomic.Uint64
	errors         atomic.Uint64
	latencyTotalNs atomic.Int64
	latencyMaxNs   atomic.Int64
}

func NewMetricsPlugin() *MetricsPlugin {
	return &MetricsPlugin{}
}

func (m *MetricsPlugin) GetName() string { return "fluxrt.metrics" }
func (m *MetricsPlugin) Cleanup() error  { return nil }

const metricsStartCtxKey ctxKey = 101
const metricsProviderCtxKey ctxKey = 102

// PreRequestHook: metrics doesn't make routing decisions - no-op.
func (m *MetricsPlugin) PreRequestHook(ctx *schemas.BifrostContext, req *schemas.BifrostRequest) error {
	return nil
}

func (m *MetricsPlugin) PreLLMHook(ctx *schemas.BifrostContext, req *schemas.BifrostRequest) (*schemas.BifrostRequest, *schemas.LLMPluginShortCircuit, error) {
	ctx.SetValue(metricsStartCtxKey, time.Now())
	prov := extractProviderName(req)
	ctx.SetValue(metricsProviderCtxKey, prov)
	return req, nil, nil
}

func (m *MetricsPlugin) PostLLMHook(ctx *schemas.BifrostContext, resp *schemas.BifrostResponse, bifrostErr *schemas.BifrostError) (*schemas.BifrostResponse, *schemas.BifrostError, error) {
	startV := ctx.Value(metricsStartCtxKey)
	provV := ctx.Value(metricsProviderCtxKey)
	start, _ := startV.(time.Time)
	prov, _ := provV.(string)
	if prov == "" {
		prov = "unknown"
	}
	latencyNs := int64(0)
	if !start.IsZero() {
		latencyNs = time.Since(start).Nanoseconds()
	}
	m.totalRequests.Add(1)
	m.totalLatencyNs.Add(latencyNs)
	if bifrostErr != nil {
		m.totalErrors.Add(1)
	}

	pm := m.getOrCreate(prov)
	pm.requests.Add(1)
	pm.latencyTotalNs.Add(latencyNs)
	for {
		cur := pm.latencyMaxNs.Load()
		if latencyNs <= cur || pm.latencyMaxNs.CompareAndSwap(cur, latencyNs) {
			break
		}
	}
	if bifrostErr != nil {
		pm.errors.Add(1)
	}
	return resp, bifrostErr, nil
}

func (m *MetricsPlugin) getOrCreate(prov string) *providerMetrics {
	if v, ok := m.perProvider.Load(prov); ok {
		return v.(*providerMetrics)
	}
	fresh := &providerMetrics{}
	actual, _ := m.perProvider.LoadOrStore(prov, fresh)
	return actual.(*providerMetrics)
}

type MetricsSnapshot struct {
	TotalRequests     uint64
	TotalErrors       uint64
	TotalAvgLatencyMs float64
	PerProvider       map[string]ProviderSnapshot
}

type ProviderSnapshot struct {
	Requests     uint64
	Errors       uint64
	AvgLatencyMs float64
	MaxLatencyMs float64
}

func (m *MetricsPlugin) Stats() MetricsSnapshot {
	total := m.totalRequests.Load()
	avg := 0.0
	if total > 0 {
		avg = float64(m.totalLatencyNs.Load()) / float64(total) / 1e6
	}
	out := MetricsSnapshot{
		TotalRequests:     total,
		TotalErrors:       m.totalErrors.Load(),
		TotalAvgLatencyMs: avg,
		PerProvider:       map[string]ProviderSnapshot{},
	}
	m.perProvider.Range(func(k, v any) bool {
		prov := k.(string)
		pm := v.(*providerMetrics)
		req := pm.requests.Load()
		pavg := 0.0
		if req > 0 {
			pavg = float64(pm.latencyTotalNs.Load()) / float64(req) / 1e6
		}
		out.PerProvider[prov] = ProviderSnapshot{
			Requests:     req,
			Errors:       pm.errors.Load(),
			AvgLatencyMs: pavg,
			MaxLatencyMs: float64(pm.latencyMaxNs.Load()) / 1e6,
		}
		return true
	})
	return out
}

const cbRingSize = 64

type cbState struct {
	openUntilNano atomic.Int64
	halfOpenProbe atomic.Bool
	ring          [cbRingSize]atomic.Int64
	ringPos       atomic.Uint32
	// lastUsedNano lets the state of an account no longer calling be forgotten.
	lastUsedNano atomic.Int64
}

// The breaker is kept per provider AND per account: one shop whose calls keep failing (its own quota, its own
// requests) is held back alone, never every shop with it (01/11, one account's rate limit cut every shop for three
// minutes). A real outage of the provider is still caught, account by account, after a few failures.
const (
	cbCallerCtxKey ctxKey = 105
	cbForgetAfter         = 10 * time.Minute
	cbSweepEvery          = 1024
)

func cbKey(prov, caller string) string {
	if caller == "" {
		return prov
	}
	return prov + "|" + caller
}

func cbProvider(key string) string {
	if i := strings.IndexByte(key, '|'); i >= 0 {
		return key[:i]
	}
	return key
}

type CircuitBreakerPlugin struct {
	threshold   int
	windowNs    int64
	openForNs   int64
	states      sync.Map
	totalOpens  atomic.Uint64
	totalShorts atomic.Uint64
	calls       atomic.Uint64
	// logger records every opening and closing: the provider, the account and the error that tripped it.
	logger *slog.Logger
}

func (c *CircuitBreakerPlugin) logTransition(msg, key string, attrs ...any) {
	if c.logger == nil {
		return
	}
	caller := ""
	if i := strings.IndexByte(key, '|'); i >= 0 {
		caller = key[i+1:]
	}
	c.logger.Warn(msg, append([]any{"provider", cbProvider(key), "caller", caller}, attrs...)...)
}

// forgetIdle drops the states of accounts that stopped calling and are not held back, so the map stays the size
// of the accounts active lately.
func (c *CircuitBreakerPlugin) forgetIdle(now int64) {
	c.states.Range(func(k, v any) bool {
		s := v.(*cbState)
		if now-s.lastUsedNano.Load() > int64(cbForgetAfter) && s.openUntilNano.Load() < now {
			c.states.Delete(k)
		}
		return true
	})
}

func NewCircuitBreakerPlugin(threshold int, window, openFor time.Duration) *CircuitBreakerPlugin {
	if threshold <= 0 {
		threshold = 3
	}
	if window <= 0 {
		window = 30 * time.Second
	}
	if openFor <= 0 {
		openFor = 5 * time.Second
	}
	return &CircuitBreakerPlugin{
		threshold: threshold,
		windowNs:  int64(window),
		openForNs: int64(openFor),
	}
}

func (c *CircuitBreakerPlugin) GetName() string { return "fluxrt.circuit_breaker" }
func (c *CircuitBreakerPlugin) Cleanup() error  { return nil }

const cbProviderCtxKey ctxKey = 103
const cbHalfOpenProbeCtxKey ctxKey = 104

func (c *CircuitBreakerPlugin) getOrCreate(key string) *cbState {
	if v, ok := c.states.Load(key); ok {
		s := v.(*cbState)
		s.lastUsedNano.Store(time.Now().UnixNano())
		return s
	}
	fresh := &cbState{}
	fresh.lastUsedNano.Store(time.Now().UnixNano())
	actual, _ := c.states.LoadOrStore(key, fresh)
	return actual.(*cbState)
}

// PreRequestHook: the circuit-breaking gate itself runs in PreLLMHook below,
// same as before this interface addition - no routing decision belongs here.
func (c *CircuitBreakerPlugin) PreRequestHook(ctx *schemas.BifrostContext, req *schemas.BifrostRequest) error {
	return nil
}

func (c *CircuitBreakerPlugin) PreLLMHook(ctx *schemas.BifrostContext, req *schemas.BifrostRequest) (*schemas.BifrostRequest, *schemas.LLMPluginShortCircuit, error) {
	prov := extractProviderName(req)
	if prov == "" {
		ctx.SetValue(cbProviderCtxKey, prov)
		return req, nil, nil
	}
	caller, _ := ctx.Value(cbCallerCtxKey).(string)
	key := cbKey(prov, caller)
	ctx.SetValue(cbProviderCtxKey, key)

	now := time.Now().UnixNano()
	if c.calls.Add(1)%cbSweepEvery == 0 {
		c.forgetIdle(now)
	}
	v, ok := c.states.Load(key)
	if !ok {
		return req, nil, nil
	}
	s := v.(*cbState)
	s.lastUsedNano.Store(now)

	openUntil := s.openUntilNano.Load()
	if openUntil == 0 {
		return req, nil, nil
	}

	if now < openUntil {
		c.totalShorts.Add(1)
		return req, shortCircuitOpen(prov), nil
	}

	if !s.halfOpenProbe.CompareAndSwap(false, true) {
		c.totalShorts.Add(1)
		return req, shortCircuitProbeInFlight(prov), nil
	}

	ctx.SetValue(cbHalfOpenProbeCtxKey, true)
	return req, nil, nil
}

func (c *CircuitBreakerPlugin) PostLLMHook(ctx *schemas.BifrostContext, resp *schemas.BifrostResponse, bifrostErr *schemas.BifrostError) (*schemas.BifrostResponse, *schemas.BifrostError, error) {
	provV := ctx.Value(cbProviderCtxKey)
	prov, _ := provV.(string)
	if prov == "" {
		return resp, bifrostErr, nil
	}

	isProbe := false
	if pv := ctx.Value(cbHalfOpenProbeCtxKey); pv != nil {
		if b, ok := pv.(bool); ok {
			isProbe = b
		}
	}

	if !cbIsHealthFailure(bifrostErr) {
		if isProbe {
			s := c.getOrCreate(prov)
			s.openUntilNano.Store(0)
			s.halfOpenProbe.Store(false)
			for i := range s.ring {
				s.ring[i].Store(0)
			}
			s.ringPos.Store(0)
			c.logTransition("llm: circuit breaker closed", prov)
		}
		return resp, bifrostErr, nil
	}

	errMsg := ""
	if bifrostErr != nil && bifrostErr.Error != nil {
		errMsg = bifrostErr.Error.Message
		if len(errMsg) > 300 {
			errMsg = errMsg[:300] + "…"
		}
	}
	c.recordFailure(prov, isProbe, errMsg)
	return resp, bifrostErr, nil
}

func cbIsHealthFailure(bifrostErr *schemas.BifrostError) bool {
	if bifrostErr == nil {
		return false
	}
	if bifrostErr.Type != nil {
		switch *bifrostErr.Type {
		case "circuit_breaker_open", "circuit_breaker_probe_in_flight":
			return false
		}
	}
	if bifrostErr.StatusCode != nil {
		sc := *bifrostErr.StatusCode
		if sc >= 400 && sc < 500 {
			return false
		}
	}
	// A refusal of the account (rate limit, quota, plan) is not an outage, even when it comes without its status,
	// in the middle of a stream.
	if bifrostErr.Error != nil && cbAccountRefusal.MatchString(bifrostErr.Error.Message) {
		return false
	}
	return true
}

var cbAccountRefusal = regexp.MustCompile(`(?i)\b429\b|rate.?limit|too many requests|quota|insufficient.?balance|resource.?exhausted|subscription.?required|exceeded`)

func (c *CircuitBreakerPlugin) recordFailure(prov string, isProbe bool, errMsg string) {
	s := c.getOrCreate(prov)
	now := time.Now().UnixNano()

	if isProbe {
		s.openUntilNano.Store(now + c.openForNs)
		s.halfOpenProbe.Store(false)
		c.totalOpens.Add(1)
		c.logTransition("llm: circuit breaker reopened after a failed probe", prov,
			"open_for_ms", c.openForNs/1e6, "err", errMsg)
		return
	}

	pos := s.ringPos.Add(1) % cbRingSize
	s.ring[pos].Store(now)

	cutoff := now - c.windowNs
	count := 0
	for i := 0; i < cbRingSize; i++ {
		if s.ring[i].Load() >= cutoff {
			count++
		}
	}
	if count >= c.threshold {
		prevOpen := s.openUntilNano.Load()
		if prevOpen == 0 || now >= prevOpen {
			c.totalOpens.Add(1)
			c.logTransition("llm: circuit breaker opened", prov, "failures", count,
				"window_ms", c.windowNs/1e6, "open_for_ms", c.openForNs/1e6, "err", errMsg)
		}
		s.openUntilNano.Store(now + c.openForNs)
	}
}

func shortCircuitOpen(prov string) *schemas.LLMPluginShortCircuit {
	typ := "circuit_breaker_open"
	return &schemas.LLMPluginShortCircuit{
		Error: &schemas.BifrostError{
			IsBifrostError: true,
			Type:           &typ,
			Error:          &schemas.ErrorField{Message: "circuit breaker open for provider " + prov},
		},
	}
}

func shortCircuitProbeInFlight(prov string) *schemas.LLMPluginShortCircuit {
	typ := "circuit_breaker_probe_in_flight"
	return &schemas.LLMPluginShortCircuit{
		Error: &schemas.BifrostError{
			IsBifrostError: true,
			Type:           &typ,
			Error:          &schemas.ErrorField{Message: "circuit breaker half-open probe in flight for provider " + prov + ", retry shortly"},
		},
	}
}

// Reset closes the breaker of a provider for every account.
func (c *CircuitBreakerPlugin) Reset(prov string) {
	c.states.Range(func(k, v any) bool {
		if cbProvider(k.(string)) != prov {
			return true
		}
		s := v.(*cbState)
		s.openUntilNano.Store(0)
		s.halfOpenProbe.Store(false)
		for i := range s.ring {
			s.ring[i].Store(0)
		}
		s.ringPos.Store(0)
		return true
	})
}

func (c *CircuitBreakerPlugin) ResetAll() {
	seen := map[string]bool{}
	c.states.Range(func(k, _ any) bool {
		if p := cbProvider(k.(string)); !seen[p] {
			seen[p] = true
			c.Reset(p)
		}
		return true
	})
}

type CircuitBreakerSnapshot struct {
	OpenProviders []string
	TotalOpens    uint64
	TotalShorts   uint64
}

func (c *CircuitBreakerPlugin) Stats() CircuitBreakerSnapshot {
	now := time.Now().UnixNano()
	open := []string{}
	seen := map[string]bool{}
	c.states.Range(func(k, v any) bool {
		prov := cbProvider(k.(string))
		s := v.(*cbState)
		until := s.openUntilNano.Load()
		if until > 0 && now < until && !seen[prov] {
			seen[prov] = true
			open = append(open, prov)
		}
		return true
	})
	return CircuitBreakerSnapshot{
		OpenProviders: open,
		TotalOpens:    c.totalOpens.Load(),
		TotalShorts:   c.totalShorts.Load(),
	}
}

func extractProviderName(req *schemas.BifrostRequest) string {
	if req == nil {
		return ""
	}
	if req.ChatRequest != nil {
		return string(req.ChatRequest.Provider)
	}
	if req.EmbeddingRequest != nil {
		return string(req.EmbeddingRequest.Provider)
	}
	if req.TextCompletionRequest != nil {
		return string(req.TextCompletionRequest.Provider)
	}
	return ""
}

type PluginSet struct {
	Audit          *AuditPlugin
	Metrics        *MetricsPlugin
	CircuitBreaker *CircuitBreakerPlugin
}

func (p *PluginSet) AsLLMPlugins() []schemas.LLMPlugin {
	out := []schemas.LLMPlugin{}
	if p.Audit != nil {
		out = append(out, p.Audit)
	}
	if p.Metrics != nil {
		out = append(out, p.Metrics)
	}
	if p.CircuitBreaker != nil {
		out = append(out, p.CircuitBreaker)
	}
	return out
}

func NewDefaultPluginSet(logger *slog.Logger, auditEnabled bool) *PluginSet {
	return NewPluginSet(logger, auditEnabled, 0, 0, 0)
}

func NewPluginSet(logger *slog.Logger, auditEnabled bool, cbThreshold int, cbWindow, cbOpenFor time.Duration) *PluginSet {
	cb := NewCircuitBreakerPlugin(cbThreshold, cbWindow, cbOpenFor)
	cb.logger = logger
	return &PluginSet{
		Audit:          NewAuditPlugin(logger, auditEnabled),
		Metrics:        NewMetricsPlugin(),
		CircuitBreaker: cb,
	}
}

var _ = errors.New
