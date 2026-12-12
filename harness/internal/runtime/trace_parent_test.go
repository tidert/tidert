package runtime_test

import (
	"context"
	"testing"

	"github.com/tidert/tidert/harness/internal/runtime"
	"github.com/tidert/tidert/runtime/pkg/harness/schema"
	"github.com/tidert/tidert/runtime/pkg/harness/sessionstore"
	"github.com/tidert/tidert/runtime/pkg/harness/traceid"
)

func TestRun_TheModelCallsOfATurnCarryTheTurnsTraceAndASubAgentTurnItsParents(t *testing.T) {
	brain := schema.Brain{Provider: "anthropic", Model: "claude-3-5-sonnet"}
	for _, c := range []struct {
		name, session, inherited string
	}{
		{"a user's turn", "sess-1", ""},
		{"a sub-agent's turn", "sub_sess-1", traceid.TraceParent("sess-0", "turn-0", "")},
	} {
		t.Run(c.name, func(t *testing.T) {
			apps := &stubApps{app: okApp(t, "", "you are helpful", brain)}
			sess := &stubSessions{state: okState(t, sessionstore.Message{Seq: 1, Role: "user", Content: "hi"}), appendSeq: 42}
			lc := okLLM()
			e := newEngine(t, apps, sess, lc)
			if _, err := e.Run(context.Background(), runtime.TurnInput{AppID: "app-1", SessionID: c.session, TraceParent: c.inherited}); err != nil {
				t.Fatalf("Run: %v", err)
			}
			started := sess.findAppend(sessionstore.EventTurnStarted)
			if started == nil || started.Turn == nil {
				t.Fatal("no turn_started event")
			}
			if started.Turn.TraceParent != c.inherited {
				t.Fatalf("the turn event carries %q, want the inherited %q", started.Turn.TraceParent, c.inherited)
			}
			want := traceid.TraceParent(c.session, started.Turn.TurnID, c.inherited)
			if lc.got == nil || lc.got.TraceParent != want {
				t.Fatalf("model call traceparent = %q, want %q", lc.got.TraceParent, want)
			}
			if c.inherited != "" && want[3:35] != c.inherited[3:35] {
				t.Fatal("the sub-agent's model call left its parent's trace")
			}
		})
	}
}
