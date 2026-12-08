package runtime_test

import (
	"context"
	"strings"
	"testing"

	runtime "github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/hooks"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func TestStopHook_HoldsTurnThenCapEnds(t *testing.T) {
	apps := &stubApps{app: okApp(t, "", "", schema.Brain{Provider: "openai", Model: "gpt-4o-mini"})}
	sess := newProjectingSessions("sess-stop")
	sess.state.Todos = []sessionstore.Todo{
		{ID: "t1", Text: "finish the migration", Status: "in_progress"},
		{ID: "t2", Text: "write the test", Status: "pending"},
	}

	lc := &stubLLM{responses: []*llm.ChatResponse{
		{Content: "All done!", Model: "gpt-4o-mini"},
	}}

	eng := hooks.New([]schema.Hook{hooks.TaskCompletionGuard}, hooks.ActionDeps{Logger: &e2eLogger{}})
	eng.Async = false

	e := newEngine(t, apps, sess, lc)
	e.Hooks = &hookSourceWith{eng: eng}

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "app-1", SessionID: "sess-stop", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if lc.calls != 2 {
		t.Fatalf("expected 2 LLM calls (held once then capped), got %d", lc.calls)
	}

	if got := sess.count(sessionstore.EventSystemMessage); got != 1 {
		t.Fatalf("expected 1 injected stop directive, got %d", got)
	}

	ev := sess.find(sessionstore.EventSystemMessage)
	if ev == nil || ev.Message == nil {
		t.Fatal("no system directive event found")
	}
	if !strings.Contains(ev.Message.Content, "t1 (in_progress)") ||
		!strings.Contains(ev.Message.Content, "t2 (pending)") {
		t.Fatalf("directive did not name the open tasks: %q", ev.Message.Content)
	}

	if !strings.Contains(ev.Message.Content, "<fluxrt-directive") ||
		!strings.Contains(ev.Message.Content, "</fluxrt-directive>") {
		t.Fatalf("stop directive not wrapped in the authority envelope: %q", ev.Message.Content)
	}
}

func TestStopHook_EmptyReplyAfterNudge_SilentStop(t *testing.T) {
	apps := &stubApps{app: okApp(t, "", "", schema.Brain{Provider: "openai", Model: "gpt-4o-mini"})}
	sess := newProjectingSessions("sess-stop-empty")
	sess.state.Todos = []sessionstore.Todo{
		{ID: "t1", Text: "build the app", Status: "in_progress"},
	}

	lc := &stubLLM{responses: []*llm.ChatResponse{
		{Content: "Sure, let's discuss.", Model: "gpt-4o-mini"},
		{Content: "", Model: "gpt-4o-mini"},
	}}

	eng := hooks.New([]schema.Hook{hooks.TaskCompletionGuard}, hooks.ActionDeps{Logger: &e2eLogger{}})
	eng.Async = false
	e := newEngine(t, apps, sess, lc)
	e.Hooks = &hookSourceWith{eng: eng}

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "app-1", SessionID: "sess-stop-empty", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if lc.calls != 2 {
		t.Fatalf("expected 2 LLM calls, got %d", lc.calls)
	}
	if got := sess.count(sessionstore.EventAssistantMessage); got != 1 {
		t.Fatalf("empty post-nudge reply must NOT create a second bubble; got %d assistant messages", got)
	}
}

func TestStopHook_DisabledByDefault(t *testing.T) {
	for _, h := range hooks.BuiltinHooks() {
		if h.ID == hooks.BuiltinTaskCompletionGuardID {
			t.Fatal("task_completion_guard must be disabled (absent from BuiltinHooks)")
		}
	}
	apps := &stubApps{app: okApp(t, "", "", schema.Brain{Provider: "openai", Model: "gpt-4o-mini"})}
	sess := newProjectingSessions("sess-stop-disabled")
	sess.state.Todos = []sessionstore.Todo{
		{ID: "t1", Text: "still open", Status: "in_progress"},
	}
	lc := &stubLLM{responses: []*llm.ChatResponse{{Content: "Done.", Model: "gpt-4o-mini"}}}

	eng := hooks.New(hooks.BuiltinHooks(), hooks.ActionDeps{Logger: &e2eLogger{}})
	eng.Async = false
	e := newEngine(t, apps, sess, lc)
	e.Hooks = &hookSourceWith{eng: eng}

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "app-1", SessionID: "sess-stop-disabled", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if lc.calls != 1 {
		t.Fatalf("disabled guard must not veto; expected 1 call, got %d", lc.calls)
	}
	if got := sess.count(sessionstore.EventSystemMessage); got != 0 {
		t.Fatalf("disabled guard must inject no directive, got %d", got)
	}
}

func TestStopHook_NoOpenTasks_EndsImmediately(t *testing.T) {
	apps := &stubApps{app: okApp(t, "", "", schema.Brain{Provider: "openai", Model: "gpt-4o-mini"})}
	sess := newProjectingSessions("sess-stop-clean")
	sess.state.Todos = []sessionstore.Todo{
		{ID: "t1", Text: "done thing", Status: "completed"},
	}
	lc := &stubLLM{responses: []*llm.ChatResponse{
		{Content: "Finished.", Model: "gpt-4o-mini"},
	}}

	eng := hooks.New([]schema.Hook{hooks.TaskCompletionGuard}, hooks.ActionDeps{Logger: &e2eLogger{}})
	eng.Async = false

	e := newEngine(t, apps, sess, lc)
	e.Hooks = &hookSourceWith{eng: eng}

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "app-1", SessionID: "sess-stop-clean", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if lc.calls != 1 {
		t.Fatalf("expected exactly 1 LLM call (no veto), got %d", lc.calls)
	}
	if got := sess.count(sessionstore.EventSystemMessage); got != 0 {
		t.Fatalf("expected 0 stop directives, got %d", got)
	}
}

func TestStopHook_MaxStopRetriesZero_Disables(t *testing.T) {
	app := okApp(t, "", "", schema.Brain{Provider: "openai", Model: "gpt-4o-mini"})
	zero := 0
	app.Definition.Runtime = &schema.RuntimeBlock{MaxStopRetries: &zero}
	apps := &stubApps{app: app}

	sess := newProjectingSessions("sess-stop-off")
	sess.state.Todos = []sessionstore.Todo{
		{ID: "t1", Text: "still open", Status: "in_progress"},
	}
	lc := &stubLLM{responses: []*llm.ChatResponse{
		{Content: "Done.", Model: "gpt-4o-mini"},
	}}

	eng := hooks.New([]schema.Hook{hooks.TaskCompletionGuard}, hooks.ActionDeps{Logger: &e2eLogger{}})
	eng.Async = false

	e := newEngine(t, apps, sess, lc)
	e.Hooks = &hookSourceWith{eng: eng}

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "app-1", SessionID: "sess-stop-off", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if lc.calls != 1 {
		t.Fatalf("max_stop_retries=0 should disable holds; expected 1 call, got %d", lc.calls)
	}
	if got := sess.count(sessionstore.EventSystemMessage); got != 0 {
		t.Fatalf("expected 0 stop directives when disabled, got %d", got)
	}
}
