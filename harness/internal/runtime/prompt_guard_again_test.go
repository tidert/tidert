package runtime_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/tidert/tidert/harness/internal/runtime"
	"github.com/tidert/tidert/runtime/pkg/harness/contextcompact"
	"github.com/tidert/tidert/runtime/pkg/harness/sessionstore"
)

type racingCompactor struct {
	sess   *projectingSessions
	grow   string
	mu     sync.Mutex
	causes []contextcompact.Cause
}

func (c *racingCompactor) CompactSession(ctx context.Context, sessionID, strategy string, keepLast int) error {
	c.mu.Lock()
	c.causes = append(c.causes, contextcompact.CauseOf(ctx))
	first := len(c.causes) == 1
	c.mu.Unlock()
	if first {
		_, err := c.sess.AppendDurable(ctx, sessionstore.Event{Type: sessionstore.EventUserMessage, SessionID: sessionID, AppID: "rt3-app", UserID: "u",
			Message: &sessionstore.MessagePayload{Role: "user", Parts: []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: c.grow}}}})
		return err
	}
	st, err := c.sess.State(sessionID)
	if err != nil || st == nil {
		return err
	}
	snap := st.Snapshot()
	res := contextcompact.Truncate(snap.Messages, contextcompact.KeepRecentOrDefault(keepLast), snap.Goal)
	if res.Dropped == 0 {
		return nil
	}
	_, err = c.sess.AppendDurable(ctx, sessionstore.Event{Type: sessionstore.EventContextCompacted, SessionID: sessionID,
		CtxCompact: &sessionstore.ContextCompactPayload{CutoffSeq: res.CutoffSeq, Summary: res.Summary, KeepRecent: keepLast, Strategy: res.Strategy, MessagesDropped: res.Dropped}})
	return err
}

func TestPromptGuard_ARequestThatGrewOverTheLimitDuringTheGuardIsCompactedNotCut(t *testing.T) {
	const window = 40_000
	limit := window - 4096
	sid := "sess-grew"
	sess := newProjectingSessions(sid)
	ask := "and the deposit?"
	body := strings.Repeat("the client confirmed the delivery address and the invoice amount ", 16)
	add := func(role sessionstore.EventType, r, text string) {
		if _, err := sess.AppendDurable(context.Background(), sessionstore.Event{Type: role, SessionID: sid, AppID: "rt3-app", UserID: "u",
			Message: &sessionstore.MessagePayload{Role: r, Parts: []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: text}}}}); err != nil {
			t.Fatal(err)
		}
	}
	size := 0
	for i := 0; size < limit*96/100; i++ {
		u, a := "note "+body, "noted "+body
		add(sessionstore.EventUserMessage, "user", u)
		add(sessionstore.EventAssistantMessage, "assistant", a)
		size += 12 + countTokens(u) + countTokens(a)
	}
	add(sessionstore.EventUserMessage, "user", ask)

	lc := &ceilingLLM{lastAsk: ask}
	e := newEngine(t, &stubApps{app: realDispatchApp()}, sess, lc)
	e.ModelWindowLookup = func(string) int { return window }
	e.PromptCounter = &fakeTokenizer{}
	comp := &racingCompactor{sess: sess, grow: strings.Repeat("one more thing about the invoice ", 400)}
	e.Compactor = comp
	if _, err := e.Run(context.Background(), runtime.TurnInput{AppID: "rt3-app", SessionID: sid, UserID: "u"}); err != nil {
		t.Fatal(err)
	}
	if len(comp.causes) < 2 {
		t.Fatalf("the compactor ran %d times: a request that grew over the limit went to the model without a compaction", len(comp.causes))
	}
	if c := comp.causes[1]; c.Measured <= c.Limit {
		t.Fatalf("the second compaction was told the request fits: %+v", c)
	}
	if lc.withNote != 0 {
		t.Fatalf("%d requests had messages put out of view with no summary", lc.withNote)
	}
	for i, n := range lc.sizes {
		if n > limit {
			t.Fatalf("call %d sent %d tokens, above the limit of %d", i, n, limit)
		}
	}
}
