package bifrost

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	schemas "github.com/maximhq/bifrost/core/schemas"
)

func newCtxForTest() *schemas.BifrostContext {
	bc, _ := schemas.NewBifrostContextWithTimeout(context.TODO(), 5*time.Second)
	return bc
}

func chatReq(provider string) *schemas.BifrostRequest {
	return &schemas.BifrostRequest{
		ChatRequest: &schemas.BifrostChatRequest{
			Provider: schemas.ModelProvider(provider),
			Model:    "test-model",
		},
	}
}

func TestAuditPlugin_LogsLineOnSuccess(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	p := NewAuditPlugin(logger, true)

	ctx := newCtxForTest()
	req, _, err := p.PreLLMHook(ctx, chatReq("anthropic"))
	if err != nil {
		t.Fatal(err)
	}
	if req == nil {
		t.Fatal("request mutated to nil")
	}

	resp := &schemas.BifrostResponse{}
	_, _, err = p.PostLLMHook(ctx, resp, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "llm.call") {
		t.Fatalf("expected audit log line; got: %s", buf.String())
	}
	if !strings.Contains(buf.String(), "success=true") {
		t.Fatalf("expected success=true ; got: %s", buf.String())
	}
}

func TestAuditPlugin_DisabledSuppresses(t *testing.T) {
	var buf bytes.Buffer
	p := NewAuditPlugin(slog.New(slog.NewTextHandler(&buf, nil)), false)
	ctx := newCtxForTest()
	p.PreLLMHook(ctx, chatReq("anthropic"))
	p.PostLLMHook(ctx, &schemas.BifrostResponse{}, nil)
	if buf.Len() != 0 {
		t.Fatalf("disabled audit must not log ; got: %s", buf.String())
	}
}

func TestAuditPlugin_FailureLogged(t *testing.T) {
	var buf bytes.Buffer
	p := NewAuditPlugin(slog.New(slog.NewTextHandler(&buf, nil)), true)
	ctx := newCtxForTest()
	p.PreLLMHook(ctx, chatReq("openai"))
	msg := "bad key"
	berr := &schemas.BifrostError{Error: &schemas.ErrorField{Message: msg}}
	p.PostLLMHook(ctx, nil, berr)
	if !strings.Contains(buf.String(), "success=false") {
		t.Fatalf("expected success=false; got: %s", buf.String())
	}
	if !strings.Contains(buf.String(), msg) {
		t.Fatalf("expected error message in log; got: %s", buf.String())
	}
}

func TestMetricsPlugin_CountsAndLatency(t *testing.T) {
	m := NewMetricsPlugin()

	for i := 0; i < 5; i++ {
		ctx := newCtxForTest()
		m.PreLLMHook(ctx, chatReq("anthropic"))
		time.Sleep(2 * time.Millisecond)
		m.PostLLMHook(ctx, &schemas.BifrostResponse{}, nil)
	}
	for i := 0; i < 3; i++ {
		ctx := newCtxForTest()
		m.PreLLMHook(ctx, chatReq("openai"))
		time.Sleep(1 * time.Millisecond)
		typ := "rate_limited"
		m.PostLLMHook(ctx, nil, &schemas.BifrostError{Type: &typ, Error: &schemas.ErrorField{Message: "x"}})
	}

	s := m.Stats()
	if s.TotalRequests != 8 {
		t.Fatalf("total_requests: %d", s.TotalRequests)
	}
	if s.TotalErrors != 3 {
		t.Fatalf("total_errors: %d", s.TotalErrors)
	}
	if s.TotalAvgLatencyMs <= 0 {
		t.Fatalf("avg latency missing: %f", s.TotalAvgLatencyMs)
	}
	ant := s.PerProvider["anthropic"]
	if ant.Requests != 5 || ant.Errors != 0 {
		t.Fatalf("anthropic: %+v", ant)
	}
	oai := s.PerProvider["openai"]
	if oai.Requests != 3 || oai.Errors != 3 {
		t.Fatalf("openai: %+v", oai)
	}
	if oai.MaxLatencyMs <= 0 {
		t.Fatalf("max latency missing: %f", oai.MaxLatencyMs)
	}
}

func TestCircuitBreaker_OpensAfterThresholdFailures(t *testing.T) {
	cb := NewCircuitBreakerPlugin(3, 1*time.Second, 500*time.Millisecond)

	for i := 0; i < 3; i++ {
		ctx := newCtxForTest()
		req, sc, _ := cb.PreLLMHook(ctx, chatReq("flaky-provider"))
		if sc != nil {
			t.Fatalf("not expected to short-circuit yet (i=%d)", i)
		}
		_ = req
		cb.PostLLMHook(ctx, nil, &schemas.BifrostError{Error: &schemas.ErrorField{Message: "boom"}})
	}

	ctx := newCtxForTest()
	_, sc, _ := cb.PreLLMHook(ctx, chatReq("flaky-provider"))
	if sc == nil {
		t.Fatal("circuit must be open after 3 failures within window")
	}
	if sc.Error == nil || sc.Error.Type == nil || *sc.Error.Type != "circuit_breaker_open" {
		t.Fatalf("expected typed circuit_breaker_open error; got: %+v", sc.Error)
	}

	st := cb.Stats()
	if len(st.OpenProviders) != 1 || st.OpenProviders[0] != "flaky-provider" {
		t.Fatalf("open providers: %v", st.OpenProviders)
	}
	if st.TotalShorts == 0 {
		t.Fatal("totalshorts not incremented")
	}
}

func TestCircuitBreaker_OneBusinessesFailuresNeverHoldBackTheOthers(t *testing.T) {
	cb := NewCircuitBreakerPlugin(3, 1*time.Second, time.Minute)
	as := func(shop string) *schemas.BifrostContext {
		ctx := newCtxForTest()
		ctx.SetValue(cbCallerCtxKey, shop)
		return ctx
	}
	for i := 0; i < 3; i++ {
		ctx := as("shop-a")
		cb.PreLLMHook(ctx, chatReq("gateway"))
		cb.PostLLMHook(ctx, nil, &schemas.BifrostError{Error: &schemas.ErrorField{Message: "boom"}})
	}
	if _, sc, _ := cb.PreLLMHook(as("shop-a"), chatReq("gateway")); sc == nil {
		t.Fatal("the business whose calls keep failing is held back")
	}
	if _, sc, _ := cb.PreLLMHook(as("shop-b"), chatReq("gateway")); sc != nil {
		t.Fatal("another business on the same provider goes on")
	}
	if st := cb.Stats(); len(st.OpenProviders) != 1 || st.OpenProviders[0] != "gateway" {
		t.Fatalf("the provider is reported once: %v", st.OpenProviders)
	}
	cb.Reset("gateway")
	if _, sc, _ := cb.PreLLMHook(as("shop-a"), chatReq("gateway")); sc != nil {
		t.Fatal("resetting the provider closes it for every account")
	}
}

func TestCircuitBreaker_OpeningAndClosingAreJournaled(t *testing.T) {
	var buf bytes.Buffer
	cb := NewPluginSet(slog.New(slog.NewTextHandler(&buf, nil)), false, 2, time.Second, 20*time.Millisecond).CircuitBreaker
	as := func() *schemas.BifrostContext {
		ctx := newCtxForTest()
		ctx.SetValue(cbCallerCtxKey, "shop-a")
		return ctx
	}
	for i := 0; i < 2; i++ {
		ctx := as()
		cb.PreLLMHook(ctx, chatReq("openai"))
		cb.PostLLMHook(ctx, nil, &schemas.BifrostError{Error: &schemas.ErrorField{Message: "upstream 502"}})
	}
	opened := buf.String()
	for _, want := range []string{"circuit breaker opened", "provider=openai", "caller=shop-a", "upstream 502", "failures=2"} {
		if !strings.Contains(opened, want) {
			t.Fatalf("the opening line names %q: %s", want, opened)
		}
	}
	time.Sleep(30 * time.Millisecond)
	ctx := as()
	cb.PreLLMHook(ctx, chatReq("openai"))
	cb.PostLLMHook(ctx, &schemas.BifrostResponse{}, nil)
	if !strings.Contains(buf.String(), "circuit breaker closed") {
		t.Fatalf("a successful probe journals the closing: %s", buf.String())
	}
}

func TestCircuitBreaker_ARateLimitWithoutItsStatusIsNoOutage(t *testing.T) {
	cb := NewCircuitBreakerPlugin(2, 1*time.Second, time.Minute)
	for _, msg := range []string{"stream: provider error: status 429", "rate limit exceeded for this account", "bifrost: Insufficient Balance", "quota exceeded"} {
		ctx := newCtxForTest()
		cb.PreLLMHook(ctx, chatReq("gateway"))
		cb.PostLLMHook(ctx, nil, &schemas.BifrostError{Error: &schemas.ErrorField{Message: msg}})
	}
	if _, sc, _ := cb.PreLLMHook(newCtxForTest(), chatReq("gateway")); sc != nil {
		t.Fatal("an account's refusal, even without its status code, never opens the breaker")
	}
}

func TestCircuitBreaker_AccountsThatStoppedCallingAreForgotten(t *testing.T) {
	cb := NewCircuitBreakerPlugin(3, time.Second, time.Second)
	for i := 0; i < 50; i++ {
		ctx := newCtxForTest()
		ctx.SetValue(cbCallerCtxKey, "shop-"+string(rune('a'+i%26))+string(rune('a'+i/26)))
		cb.PreLLMHook(ctx, chatReq("gateway"))
		cb.PostLLMHook(ctx, nil, &schemas.BifrostError{Error: &schemas.ErrorField{Message: "boom"}})
	}
	cb.forgetIdle(time.Now().Add(cbForgetAfter + time.Minute).UnixNano())
	n := 0
	cb.states.Range(func(_, _ any) bool { n++; return true })
	if n != 0 {
		t.Fatalf("the breaker keeps only the accounts active lately: %d left", n)
	}
}

func TestCircuitBreaker_ClosesAfterCooldown(t *testing.T) {
	cb := NewCircuitBreakerPlugin(2, 1*time.Second, 100*time.Millisecond)

	for i := 0; i < 2; i++ {
		ctx := newCtxForTest()
		cb.PreLLMHook(ctx, chatReq("p"))
		cb.PostLLMHook(ctx, nil, &schemas.BifrostError{Error: &schemas.ErrorField{Message: "x"}})
	}
	if _, sc, _ := cb.PreLLMHook(newCtxForTest(), chatReq("p")); sc == nil {
		t.Fatal("should be open")
	}
	time.Sleep(150 * time.Millisecond)
	if _, sc, _ := cb.PreLLMHook(newCtxForTest(), chatReq("p")); sc != nil {
		t.Fatalf("should be closed after cooldown ; got %+v", sc)
	}
}

func TestCircuitBreaker_QuotaErrorNeverOpens(t *testing.T) {
	cb := NewCircuitBreakerPlugin(3, 1*time.Second, 1*time.Second)
	status := 429
	for i := 0; i < 20; i++ {
		ctx := newCtxForTest()
		_, sc, _ := cb.PreLLMHook(ctx, chatReq("openai"))
		if sc != nil {
			t.Fatalf("quota 429 must never short-circuit (i=%d)", i)
		}
		cb.PostLLMHook(ctx, nil, &schemas.BifrostError{
			StatusCode: &status,
			Error:      &schemas.ErrorField{Message: "quota exceeded"},
		})
	}
	if _, sc, _ := cb.PreLLMHook(newCtxForTest(), chatReq("openai")); sc != nil {
		t.Fatal("circuit must stay CLOSED under a flood of 429 quota errors")
	}
}

func TestCircuitBreaker_ClientErrorsNeverOpen(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 422, 429} {
		cb := NewCircuitBreakerPlugin(2, 1*time.Second, 1*time.Second)
		sc4 := status
		for i := 0; i < 5; i++ {
			ctx := newCtxForTest()
			cb.PreLLMHook(ctx, chatReq("p"))
			cb.PostLLMHook(ctx, nil, &schemas.BifrostError{
				StatusCode: &sc4,
				Error:      &schemas.ErrorField{Message: "client error"},
			})
		}
		if _, sc, _ := cb.PreLLMHook(newCtxForTest(), chatReq("p")); sc != nil {
			t.Fatalf("status %d must not open the circuit", status)
		}
	}
}

func TestCircuitBreaker_ServerAndTransportErrorsOpen(t *testing.T) {
	cb := NewCircuitBreakerPlugin(2, 1*time.Second, 1*time.Second)
	s503 := 503
	for i := 0; i < 2; i++ {
		ctx := newCtxForTest()
		cb.PreLLMHook(ctx, chatReq("p"))
		cb.PostLLMHook(ctx, nil, &schemas.BifrostError{
			StatusCode: &s503,
			Error:      &schemas.ErrorField{Message: "upstream down"},
		})
	}
	if _, sc, _ := cb.PreLLMHook(newCtxForTest(), chatReq("p")); sc == nil {
		t.Fatal("503 must open the circuit")
	}

	cb2 := NewCircuitBreakerPlugin(2, 1*time.Second, 1*time.Second)
	for i := 0; i < 2; i++ {
		ctx := newCtxForTest()
		cb2.PreLLMHook(ctx, chatReq("q"))
		cb2.PostLLMHook(ctx, nil, &schemas.BifrostError{Error: &schemas.ErrorField{Message: "connection refused"}})
	}
	if _, sc, _ := cb2.PreLLMHook(newCtxForTest(), chatReq("q")); sc == nil {
		t.Fatal("transport failure (status 0) must open the circuit")
	}
}

func TestCircuitBreaker_DoesNotOpenForSuccess(t *testing.T) {
	cb := NewCircuitBreakerPlugin(2, 1*time.Second, 1*time.Second)
	for i := 0; i < 10; i++ {
		ctx := newCtxForTest()
		cb.PreLLMHook(ctx, chatReq("ok"))
		cb.PostLLMHook(ctx, &schemas.BifrostResponse{}, nil)
	}
	if _, sc, _ := cb.PreLLMHook(newCtxForTest(), chatReq("ok")); sc != nil {
		t.Fatal("success calls must not open the circuit")
	}
}

func TestCircuitBreaker_PerProviderIsolation(t *testing.T) {
	cb := NewCircuitBreakerPlugin(2, 1*time.Second, 1*time.Second)
	for i := 0; i < 2; i++ {
		ctx := newCtxForTest()
		cb.PreLLMHook(ctx, chatReq("A"))
		cb.PostLLMHook(ctx, nil, &schemas.BifrostError{Error: &schemas.ErrorField{Message: "fail"}})
	}
	for i := 0; i < 5; i++ {
		ctx := newCtxForTest()
		cb.PreLLMHook(ctx, chatReq("B"))
		cb.PostLLMHook(ctx, &schemas.BifrostResponse{}, nil)
	}
	if _, sc, _ := cb.PreLLMHook(newCtxForTest(), chatReq("A")); sc == nil {
		t.Fatal("A must be open")
	}
	if _, sc, _ := cb.PreLLMHook(newCtxForTest(), chatReq("B")); sc != nil {
		t.Fatal("B must NOT be affected by A's circuit")
	}
}

func TestPluginSet_AsLLMPlugins_ReturnsAllThree(t *testing.T) {
	ps := NewDefaultPluginSet(slog.Default(), false)
	list := ps.AsLLMPlugins()
	if len(list) != 3 {
		t.Fatalf("expected 3 plugins, got %d", len(list))
	}
	names := map[string]bool{}
	for _, p := range list {
		names[p.GetName()] = true
	}
	for _, want := range []string{"fluxrt.audit", "fluxrt.metrics", "fluxrt.circuit_breaker"} {
		if !names[want] {
			t.Errorf("missing plugin %s in set", want)
		}
	}
}
