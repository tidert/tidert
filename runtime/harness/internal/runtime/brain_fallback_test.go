package runtime_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	dgruntime "github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func brainFallbackApp() *appmgr.RuntimeApp {
	app := realDispatchApp()
	app.Definition.Agents[0].Brain.Fallback = &schema.Brain{
		Provider: "deepseek", Model: "deepseek-chat", Backend: "openai_compat",
	}
	return app
}

// stubLLMBillingFallback fails every call to the primary model with a
// billing-classified error and succeeds on the fallback model, so the test
// proves the request was actually rebuilt around Brain.Fallback - not just
// retried against the same (broken) primary.
type stubLLMBillingFallback struct {
	calls         atomic.Int32
	sawFallback   atomic.Bool
	sawPrimaryTwo atomic.Bool
}

func (s *stubLLMBillingFallback) Chat(_ context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	n := s.calls.Add(1)
	if req.Model == "deepseek-chat" {
		s.sawFallback.Store(true)
		return &llm.ChatResponse{Content: "ok from fallback"}, nil
	}
	if n > 1 {
		s.sawPrimaryTwo.Store(true)
	}
	return nil, errors.New("insufficient_balance: quota exceeded, please check your billing")
}

func TestBrainFallback_SwitchesOnBillingError(t *testing.T) {
	app := brainFallbackApp()
	apps := &stubApps{app: app}
	sess := newProjectingSessions("sess-fb")
	lc := &stubLLMBillingFallback{}

	e := newEngine(t, apps, sess, lc)
	_, err := e.Run(context.Background(), dgruntime.TurnInput{
		AppID: "rt3-app", SessionID: "sess-fb", UserID: "u",
	})
	if err != nil {
		t.Fatalf("turn should complete via the fallback brain, got: %v", err)
	}
	if lc.calls.Load() != 2 {
		t.Errorf("LLM called %d times, want 2 (primary fails, fallback succeeds)", lc.calls.Load())
	}
	if !lc.sawFallback.Load() {
		t.Error("expected a call carrying the fallback model (deepseek-chat)")
	}
	if lc.sawPrimaryTwo.Load() {
		t.Error("primary model must not be retried a second time on a billing error - it should fall over immediately")
	}
	if ev := sess.find(sessionstore.EventTurnEnded); ev == nil || ev.Turn == nil || ev.Turn.Status != "done" {
		t.Errorf("turn must end as done after the fallback succeeds, got %+v", ev)
	}
	// The billing error must NOT have gone through the normal retry/backoff
	// path - no turn_retry event should have been emitted for it.
	if ev := sess.find(sessionstore.EventTurnRetry); ev != nil {
		t.Errorf("billing fallback must not emit a normal turn_retry event, got %+v", ev)
	}
}

type stubLLMRateLimited struct {
	primary  atomic.Int32
	fallback atomic.Int32
}

func (s *stubLLMRateLimited) Chat(_ context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	if req.Model == "deepseek-chat" {
		s.fallback.Add(1)
		return &llm.ChatResponse{Content: "ok from fallback"}, nil
	}
	s.primary.Add(1)
	return nil, errors.New("HTTP 429 Too Many Requests: rate limit exceeded")
}

func TestBrainFallback_TakesOverWhenTheProviderKeepsRefusing(t *testing.T) {
	oldCap := dgruntime.TurnRetryBackoffCap
	dgruntime.TurnRetryBackoffCap = time.Millisecond
	defer func() { dgruntime.TurnRetryBackoffCap = oldCap }()

	app := brainFallbackApp()
	sess := newProjectingSessions("sess-rl")
	lc := &stubLLMRateLimited{}
	e := newEngine(t, &stubApps{app: app}, sess, lc)
	if _, err := e.Run(context.Background(), dgruntime.TurnInput{AppID: "rt3-app", SessionID: "sess-rl", UserID: "u"}); err != nil {
		t.Fatalf("a rate-limited turn must finish on the fallback brain, got: %v", err)
	}
	if lc.primary.Load() != 3 || lc.fallback.Load() != 1 {
		t.Fatalf("the primary gets its first try and two retries, then the fallback answers: primary=%d fallback=%d", lc.primary.Load(), lc.fallback.Load())
	}
	if ev := sess.find(sessionstore.EventTurnEnded); ev == nil || ev.Turn == nil || ev.Turn.Status != "done" {
		t.Errorf("turn must end as done, got %+v", ev)
	}
}

func TestBrainFallback_NeverUsedWithoutOne(t *testing.T) {
	app := realDispatchApp() // no Brain.Fallback set
	apps := &stubApps{app: app}
	sess := newProjectingSessions("sess-nofb")
	lc := &stubLLMBillingFallback{}

	e := newEngine(t, apps, sess, lc)
	_, err := e.Run(context.Background(), dgruntime.TurnInput{
		AppID: "rt3-app", SessionID: "sess-nofb", UserID: "u",
	})
	if err == nil {
		t.Fatal("without a fallback brain, a billing error must surface as a turn error, not succeed")
	}
	if lc.calls.Load() != 1 {
		t.Errorf("LLM called %d times, want exactly 1 (billing errors are not retried without a fallback)", lc.calls.Load())
	}
}
