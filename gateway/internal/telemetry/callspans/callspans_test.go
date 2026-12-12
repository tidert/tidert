package callspans

import (
	"testing"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/tidert/tidert/gateway/internal/db"
)

func spans(t *testing.T) (*Spans, *tracetest.SpanRecorder) {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	return New(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)).Tracer("test")), rec
}

func str(s string) *string { return &s }

func TestCallSpans_ACallOfATracedTurnIsDrawnUnderThatTurnWithItsCost(t *testing.T) {
	s, rec := spans(t)
	at := time.Date(2026, 12, 12, 15, 0, 10, 0, time.UTC)
	s.Observe(db.UsageEvent{
		UserID: "u1", Provider: "anthropic", Model: "claude-sonnet-5.5", Kind: "chat",
		PromptTokens: 18000, CompletionTokens: 400, CacheReadTokens: 17000, TotalCostUSD: 0.012, LatencyMS: 2100,
		AppID: str("assistant"), ExternalSID: str("s1"),
		TraceID: str("4bf92f3577b34da6a3ce929d0e0e4736"), ParentSpanID: str("00f067aa0ba902b7"), At: at,
	})
	got := rec.Ended()
	if len(got) != 1 {
		t.Fatalf("spans = %d", len(got))
	}
	sp := got[0]
	if sp.SpanContext().TraceID().String() != "4bf92f3577b34da6a3ce929d0e0e4736" || sp.Parent().SpanID().String() != "00f067aa0ba902b7" {
		t.Fatalf("the call is not under its turn: trace %s parent %s", sp.SpanContext().TraceID(), sp.Parent().SpanID())
	}
	if !sp.EndTime().Equal(at) || sp.EndTime().Sub(sp.StartTime()) != 2100*time.Millisecond {
		t.Fatalf("the span does not cover the call: %v to %v", sp.StartTime(), sp.EndTime())
	}
	want := map[string]any{"gateway.cost.usd": 0.012, "gen_ai.usage.input_tokens": int64(18000), "gateway.usage.cache_read_tokens": int64(17000), "gateway.session_id": "s1"}
	for _, kv := range sp.Attributes() {
		if v, ok := want[string(kv.Key)]; ok {
			if kv.Value.AsInterface() != v {
				t.Errorf("%s = %v, want %v", kv.Key, kv.Value.AsInterface(), v)
			}
			delete(want, string(kv.Key))
		}
	}
	if len(want) > 0 {
		t.Fatalf("missing attributes: %v", want)
	}
}

func TestCallSpans_ACallWithoutATraceIsItsOwnTraceAndAFailureIsMarked(t *testing.T) {
	s, rec := spans(t)
	s.Observe(db.UsageEvent{UserID: "u1", Provider: "openai", Model: "m", ErrorClass: str("upstream_error"), ErrorCode: str("rate_limit"), At: time.Now()})
	sp := rec.Ended()[0]
	if sp.Parent().IsValid() {
		t.Fatal("an untraced call got a parent")
	}
	if sp.Status().Description != "upstream_error: rate_limit" {
		t.Fatalf("status = %+v", sp.Status())
	}
}

func BenchmarkObserve(b *testing.B) {
	s := New(sdktrace.NewTracerProvider().Tracer("bench"))
	e := db.UsageEvent{UserID: "u1", Provider: "anthropic", Model: "m", PromptTokens: 1, AppID: str("a"), ExternalSID: str("s"),
		TraceID: str("4bf92f3577b34da6a3ce929d0e0e4736"), ParentSpanID: str("00f067aa0ba902b7"), At: time.Now()}
	for i := 0; i < b.N; i++ {
		s.Observe(e)
	}
}
