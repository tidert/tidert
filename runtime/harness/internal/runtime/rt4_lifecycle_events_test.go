package runtime_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/hooks"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy/approval"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func appendUserMsg(t *testing.T, sess *projectingSessions, sid, content string) {
	t.Helper()
	if _, err := sess.AppendDurable(context.Background(), sessionstore.Event{
		Type:      sessionstore.EventUserMessage,
		SessionID: sid,
		Message:   &sessionstore.MessagePayload{Role: "user", Content: content},
	}); err != nil {
		t.Fatalf("append user msg: %v", err)
	}
}

func TestRT4Lifecycle_SessionStartFiresFirstTurnOnly(t *testing.T) {
	app := realDispatchApp()
	apps := &stubApps{app: app}
	sess := newProjectingSessions("sess-ss")

	logger := &rt4Logger{}
	eng := hooks.New([]schema.Hook{
		makeLogHook("ss", schema.HookEventSessionStart, "marker_ss"),
	}, hooks.ActionDeps{Logger: logger})
	eng.Async = false

	lc := &stubLLM{resp: &llm.ChatResponse{Content: "ok"}}
	e := newEngine(t, apps, sess, lc)
	e.Hooks = &hookSourceWith{eng: eng}

	appendUserMsg(t, sess, "sess-ss", "hello one")
	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "rt3-app", SessionID: "sess-ss", UserID: "u",
	}); err != nil {
		t.Fatalf("Run #1: %v", err)
	}
	if got := logger.count("marker_ss"); got != 1 {
		t.Fatalf("session_start fired %d times on first turn, want 1", got)
	}

	appendUserMsg(t, sess, "sess-ss", "hello two")
	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "rt3-app", SessionID: "sess-ss", UserID: "u",
	}); err != nil {
		t.Fatalf("Run #2: %v", err)
	}
	if got := logger.count("marker_ss"); got != 1 {
		t.Errorf("session_start fired again on second turn (count=%d, want 1)", got)
	}
}

func TestRT4Lifecycle_ErrorHookFiresWithErrorType(t *testing.T) {
	app := realDispatchApp()
	apps := &stubApps{app: app}
	sess := newProjectingSessions("sess-err")

	logger := &rt4Logger{}
	hk := schema.Hook{
		ID:        "er",
		On:        schema.HookEventError,
		Condition: schema.HookCondition{Type: "error_type", Params: map[string]any{"match": "llm boom"}},
		Action:    schema.HookAction{Type: "log", Params: map[string]any{"message": "marker_err"}},
	}
	eng := hooks.New([]schema.Hook{hk}, hooks.ActionDeps{Logger: logger})
	eng.Async = false

	lc := &stubLLM{err: errors.New("llm boom")}
	e := newEngine(t, apps, sess, lc)
	e.Hooks = &hookSourceWith{eng: eng}

	oldRetries := runtime.MaxTurnRetries
	runtime.MaxTurnRetries = 0
	defer func() { runtime.MaxTurnRetries = oldRetries }()
	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "rt3-app", SessionID: "sess-err", UserID: "u",
	}); err == nil {
		t.Fatal("expected Run to return the LLM error")
	}
	if got := logger.count("marker_err"); got != 1 {
		t.Errorf("error hook (error_type=llm boom) fired %d times, want 1 — ErrorType not fed or event not emitted", got)
	}
}

func TestRT4Lifecycle_FireLifecycle_SessionEndAndPreCompact(t *testing.T) {
	app := realDispatchApp()
	apps := &stubApps{app: app}
	sess := newProjectingSessions("sess-lc")

	logger := &rt4Logger{}
	eng := hooks.New([]schema.Hook{
		makeLogHook("se", schema.HookEventSessionEnd, "marker_se"),
		makeLogHook("pc", schema.HookEventPreCompact, "marker_pc"),
	}, hooks.ActionDeps{Logger: logger})
	eng.Async = false

	lc := &stubLLM{resp: &llm.ChatResponse{Content: "ok"}}
	e := newEngine(t, apps, sess, lc)
	e.Hooks = &hookSourceWith{eng: eng}

	e.FireLifecycle(context.Background(), schema.HookEventSessionEnd, "rt3-app", "sess-lc", "u")
	e.FireLifecycle(context.Background(), schema.HookEventPreCompact, "rt3-app", "sess-lc", "u")

	if got := logger.count("marker_se"); got != 1 {
		t.Errorf("session_end fired %d times, want 1", got)
	}
	if got := logger.count("marker_pc"); got != 1 {
		t.Errorf("pre_compact fired %d times, want 1", got)
	}
}

func TestRT4Lifecycle_FireLifecycle_NilSafe(t *testing.T) {
	app := realDispatchApp()
	apps := &stubApps{app: app}
	sess := newProjectingSessions("sess-nil")
	lc := &stubLLM{resp: &llm.ChatResponse{Content: "ok"}}
	e := newEngine(t, apps, sess, lc)
	e.Hooks = nil

	_ = e.FireLifecycle(context.Background(), schema.HookEventSessionEnd, "rt3-app", "sess-nil", "u")
}

func TestRT4Lifecycle_ApprovalRequestHookFires(t *testing.T) {
	s := buildApprovalScenario(t, []string{"bash"}, 60)

	logger := &rt4Logger{}
	eng := hooks.New([]schema.Hook{
		makeLogHook("ar", schema.HookEventApprovalRequest, "marker_approval"),
	}, hooks.ActionDeps{Logger: logger})
	eng.Async = false
	s.e.Hooks = &hookSourceWith{eng: eng}

	done := make(chan error, 1)
	go func() {
		_, err := s.e.Run(context.Background(), runtime.TurnInput{
			AppID: "app-1", SessionID: "sess-1", UserID: "user-A",
		})
		done <- err
	}()

	deadline := time.Now().Add(2 * time.Second)
	for logger.count("marker_approval") == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if logger.count("marker_approval") == 0 {
		t.Fatal("approval_request hook did not fire when the gate enqueued a request")
	}

	if ev := s.sess.findAppend(sessionstore.EventApprovalRequest); ev != nil && ev.Approval != nil {
		s.registry.Resolve(ev.Approval.ID, approval.Resolution{Result: approval.ResultApproved})
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("turn did not finish after approval resolution")
	}
}
