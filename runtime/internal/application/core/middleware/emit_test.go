package middleware

import (
	"context"
	"errors"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/domain/ports"
)

type recordingSink struct{ events []sessionstore.Event }

func (s *recordingSink) AppendDurable(_ context.Context, ev sessionstore.Event) (uint64, error) {
	s.events = append(s.events, ev)
	return uint64(len(s.events)), nil
}

type scriptedMW struct {
	name  string
	short bool
	err   error
}

func (m scriptedMW) Name() string { return m.name }

func (m scriptedMW) Before(context.Context, *ports.MiddlewareContext) (string, bool, error) {
	return "", m.short, m.err
}

func (m scriptedMW) After(_ context.Context, _ *ports.MiddlewareContext, response string, _ []ports.LLMToolCall) (string, error) {
	return response, nil
}

func TestPipelineSaysWhichMiddlewareRan(t *testing.T) {
	sink := &recordingSink{}
	p := New([]ports.AppMiddleware{
		scriptedMW{name: "mask_secrets"},
		scriptedMW{name: "prompt_inject"},
	}, nil).WithSink(sink, "probe")

	mctx := &ports.MiddlewareContext{SessionID: "s1", AgentID: "main", UserID: "u"}
	if _, _, err := p.Before(context.Background(), mctx); err != nil {
		t.Fatalf("before: %v", err)
	}

	if len(sink.events) != 2 {
		t.Fatalf("each middleware that ran must say so, got %d", len(sink.events))
	}
	for i, want := range []string{"mask_secrets", "prompt_inject"} {
		ev := sink.events[i]
		if ev.Type != sessionstore.EventMiddlewareRan {
			t.Fatalf("event %d has type %q", i, ev.Type)
		}
		if ev.Middleware == nil || ev.Middleware.Name != want {
			t.Fatalf("event %d must name %q, got %+v", i, want, ev.Middleware)
		}
		if ev.Middleware.Phase != "before" || ev.Middleware.AgentID != "main" {
			t.Fatalf("event %d must carry its phase and agent: %+v", i, ev.Middleware)
		}
		if ev.SessionID != "s1" || ev.AppID != "probe" {
			t.Fatalf("event %d must be addressed to the watched session: %+v", i, ev)
		}
	}
}

func TestPipelineSaysWhenAMiddlewareStops(t *testing.T) {
	sink := &recordingSink{}
	p := New([]ports.AppMiddleware{
		scriptedMW{name: "content_filter", short: true},
		scriptedMW{name: "never_reached"},
	}, nil).WithSink(sink, "probe")

	if _, sc, _ := p.Before(context.Background(), &ports.MiddlewareContext{SessionID: "s1"}); !sc {
		t.Fatal("the filter short-circuits")
	}
	if len(sink.events) != 1 {
		t.Fatalf("only what ran is reported, got %d", len(sink.events))
	}
	if !sink.events[0].Middleware.Blocked {
		t.Fatal("a middleware that stopped the turn must be marked blocked, or the canvas shows it as a pass-through")
	}
}

func TestPipelineReportsAFailingMiddleware(t *testing.T) {
	sink := &recordingSink{}
	p := New([]ports.AppMiddleware{
		scriptedMW{name: "rag_inject", err: errors.New("retriever down")},
	}, nil).WithSink(sink, "probe")

	if _, _, err := p.Before(context.Background(), &ports.MiddlewareContext{SessionID: "s1"}); err == nil {
		t.Fatal("the error must surface")
	}
	if len(sink.events) != 1 || sink.events[0].Middleware.Error == "" {
		t.Fatalf("the failure must reach the watcher: %+v", sink.events)
	}
}

func TestPipelineWithoutSessionStaysQuiet(t *testing.T) {
	sink := &recordingSink{}
	p := New([]ports.AppMiddleware{scriptedMW{name: "mask_secrets"}}, nil).WithSink(sink, "probe")
	if _, _, err := p.Before(context.Background(), &ports.MiddlewareContext{}); err != nil {
		t.Fatal(err)
	}
	if len(sink.events) != 0 {
		t.Fatal("no session to watch means nothing to broadcast")
	}
}
