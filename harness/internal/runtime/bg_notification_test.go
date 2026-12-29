package runtime_test

import (
	"context"
	"strings"
	"testing"

	"github.com/tidert/tidert/harness/internal/runtime"
	"github.com/tidert/tidert/runtime/pkg/harness/llm"
	"github.com/tidert/tidert/runtime/pkg/harness/sessionstore"
)

type fakeBgNotification struct{ text string }

func (f fakeBgNotification) Message() string { return f.text }

type fakeBgNotifier struct {
	queues map[string][]runtime.BackgroundNotification
}

func (f *fakeBgNotifier) DrainNotifications(sessionID string) []runtime.BackgroundNotification {
	out := f.queues[sessionID]
	delete(f.queues, sessionID)
	return out
}

func TestBgNotification_InjectsAtTurnStart(t *testing.T) {
	app := realDispatchApp()
	apps := &stubApps{app: app}
	sess := newProjectingSessions("sess-1")
	lc := &stubLLM{resp: &llm.ChatResponse{Content: "noted"}}

	notif := &fakeBgNotifier{queues: map[string][]runtime.BackgroundNotification{
		"sess-1": {
			fakeBgNotification{text: "[BACKGROUND TASK COMPLETED] task_id=a1 tool=db.sql elapsed=2.5s"},
			fakeBgNotification{text: "[BACKGROUND TASK FAILED] task_id=b2 tool=shell.bash elapsed=0.3s"},
		},
	}}

	e := newEngine(t, apps, sess, lc)
	e.BackgroundNotifications = notif

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "rt3-app", SessionID: "sess-1", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	gotSys := 0
	var combined string
	for _, ev := range sess.events {
		if ev.Type == sessionstore.EventSystemMessage && ev.Message != nil {
			if ev.Message.Role != "system" {
				t.Errorf("background directive role = %q, want system", ev.Message.Role)
			}
			combined += ev.Message.Content + "|"
			if src, _ := ev.Message.Extra["source"].(string); src != "background_notification" {
				t.Errorf("directive source = %q, want background_notification", src)
			}
			gotSys++
		}
	}
	if gotSys < 2 {
		t.Errorf("expected at least 2 system-directive events, got %d : %q", gotSys, combined)
	}
	if !strings.Contains(combined, "task_id=a1") {
		t.Errorf("first notification missing : %q", combined)
	}
	if !strings.Contains(combined, "task_id=b2") {
		t.Errorf("second notification missing : %q", combined)
	}

	if lc.got == nil {
		t.Fatal("LLM was not called")
	}
	var sysHit bool
	for _, m := range lc.got.Messages {
		if m.Role == "system" && strings.Contains(m.Content, "task_id=a1") {
			sysHit = true
		}
	}
	if !sysHit {
		t.Error("background directive did not reach the LLM as a system message")
	}
}

func TestBgNotification_NilNotifierIsHarmless(t *testing.T) {
	app := realDispatchApp()
	apps := &stubApps{app: app}
	sess := newProjectingSessions("sess-1")
	lc := &stubLLM{resp: &llm.ChatResponse{Content: "ok"}}

	e := newEngine(t, apps, sess, lc)
	e.BackgroundNotifications = nil

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "rt3-app", SessionID: "sess-1", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

func TestBgNotification_EmptyQueueSkipsInjection(t *testing.T) {
	app := realDispatchApp()
	apps := &stubApps{app: app}
	sess := newProjectingSessions("sess-1")
	lc := &stubLLM{resp: &llm.ChatResponse{Content: "ok"}}

	notif := &fakeBgNotifier{queues: map[string][]runtime.BackgroundNotification{}}
	e := newEngine(t, apps, sess, lc)
	e.BackgroundNotifications = notif

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "rt3-app", SessionID: "sess-1", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	for _, ev := range sess.events {
		if ev.Type == sessionstore.EventSystemMessage && ev.Message != nil {
			if strings.HasPrefix(ev.Message.Content, "[BACKGROUND TASK") {
				t.Errorf("unexpected bg notif injected : %q", ev.Message.Content)
			}
		}
	}
}

func TestBgNotification_DrainedMidTurnBetweenToolSteps(t *testing.T) {
	app := realDispatchApp()
	apps := &stubApps{app: app}
	sess := newProjectingSessions("sess-mid")
	addUser(t, sess, "sess-mid", "start dev server and verify")

	notif := &fakeBgNotifier{queues: map[string][]runtime.BackgroundNotification{}}
	cb, disp := buildRealBus(t, t.TempDir())

	step := 0
	var step1SawBg bool
	lc := &funcChatLLM{fn: func(_ context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
		step++
		if step == 1 {
			// Background task finishes while step 0 tool call is in flight:
			notif.queues["sess-mid"] = []runtime.BackgroundNotification{
				fakeBgNotification{text: "[BACKGROUND TASK READY] task_id=dev-3005 tool=bash.run elapsed=1.7s"},
			}
			return &llm.ChatResponse{
				ToolCalls: []llm.ChatToolCall{{
					ID:        "c1",
					Name:      "filesystem.read",
					Arguments: map[string]any{"path": "missing.txt"},
				}},
			}, nil
		}
		for _, m := range req.Messages {
			if m.Role == "system" && strings.Contains(m.Content, "task_id=dev-3005") {
				step1SawBg = true
			}
		}
		return &llm.ChatResponse{Content: "all verified"}, nil
	}}

	e := newEngine(t, apps, sess, lc)
	e.Context = cb
	e.Dispatcher = disp
	e.BackgroundNotifications = notif

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "rt3-app", SessionID: "sess-mid", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !step1SawBg {
		t.Fatal("expected mid-turn background notification to be drained and delivered on step 1")
	}
	if rem := len(notif.DrainNotifications("sess-mid")); rem != 0 {
		t.Fatalf("expected 0 remaining notifications at turn end, got %d", rem)
	}
}
