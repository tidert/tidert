package routes

import (
	"net/http/httptest"
	"testing"

	"github.com/tidert/tidert/gateway/internal/db"
)

func TestTraceParent_ACallFromATracedTurnIsRecordedUnderItsTrace(t *testing.T) {
	r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	r.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	r.Header.Set("X-Runtime-Session-Id", "s1")
	var e db.UsageEvent
	attachAttribution(&e, chatAttribution(r))
	if e.TraceID == nil || *e.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("trace id = %v", e.TraceID)
	}
	if e.ParentSpanID == nil || *e.ParentSpanID != "00f067aa0ba902b7" {
		t.Fatalf("parent span id = %v", e.ParentSpanID)
	}
	if e.ExternalSID == nil || *e.ExternalSID != "s1" {
		t.Fatalf("the session was lost: %v", e.ExternalSID)
	}
}

func TestTraceParent_ACallWithoutAValidTraceIsRecordedAsBefore(t *testing.T) {
	for _, v := range []string{
		"",
		"garbage",
		"01-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
		"00-4BF92F3577B34DA6A3CE929D0E0E4736-00f067aa0ba902b7-01",
		"00-00000000000000000000000000000000-00f067aa0ba902b7-01",
		"00-4bf92f3577b34da6a3ce929d0e0e4736-0000000000000000-01",
		"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01-extra",
	} {
		r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
		if v != "" {
			r.Header.Set("traceparent", v)
		}
		var e db.UsageEvent
		attachAttribution(&e, chatAttribution(r))
		if e.TraceID != nil || e.ParentSpanID != nil {
			t.Errorf("%q: recorded a trace", v)
		}
	}
}

func BenchmarkTraceParent(b *testing.B) {
	for i := 0; i < b.N; i++ {
		traceParent("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	}
}
