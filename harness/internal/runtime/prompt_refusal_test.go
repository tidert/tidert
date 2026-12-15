package runtime_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/tidert/tidert/harness/internal/runtime"
	"github.com/tidert/tidert/runtime/pkg/harness/contextcompact"
	"github.com/tidert/tidert/runtime/pkg/harness/llm"
)

type strictLLM struct {
	mu    sync.Mutex
	limit int
	sizes []int
}

func (s *strictLLM) Chat(_ context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := requestSize(req) * 2
	s.sizes = append(s.sizes, n)
	if n > s.limit {
		return nil, fmt.Errorf("This model's maximum context length is %d tokens. However, your messages resulted in %d tokens.", s.limit, n)
	}
	return &llm.ChatResponse{Content: "done", Usage: llm.Usage{PromptTokens: n}}, nil
}

type strategyCompactor struct {
	recordingCompactor
	strategies []string
}

func (c *strategyCompactor) CompactSession(ctx context.Context, sid, strategy string, keep int) error {
	c.strategies = append(c.strategies, strategy)
	return c.recordingCompactor.CompactSession(ctx, sid, strategy, keep)
}

func TestPromptRefusal_ARequestTheProviderRefusesIsSummarizedAndSentAgain(t *testing.T) {
	const window = 40_000
	sid := "sess-refused"
	sess := newProjectingSessions(sid)
	seedLongConversation(t, sess, sid, 100, "and then?")
	lc := &strictLLM{limit: window}
	e := newEngine(t, &stubApps{app: realDispatchApp()}, sess, lc)
	e.ModelWindowLookup = func(string) int { return window }
	comp := &strategyCompactor{recordingCompactor: recordingCompactor{sess: sess}}
	e.Compactor = comp

	if _, err := e.Run(context.Background(), runtime.TurnInput{AppID: "rt3-app", SessionID: sid, UserID: "u"}); err != nil {
		t.Fatalf("the turn failed instead of recovering: %v (requests of %v tokens)", err, lc.sizes)
	}
	t.Logf("requests: %v, strategies: %v", lc.sizes, comp.strategies)
	if len(lc.sizes) != 2 || lc.sizes[0] <= window || lc.sizes[1] > window {
		t.Fatalf("one request refused, then one accepted, got requests of %v tokens", lc.sizes)
	}
	last := comp.strategies[len(comp.strategies)-1]
	if last != contextcompact.StrategySummarize {
		t.Fatalf("a refused conversation must be compacted with the app's strategy, got %q", last)
	}
}

func TestPromptRefusal_TheProvidersCountWinsOverTheEstimate(t *testing.T) {
	const window = 40_000
	sid := "sess-dense"
	sess := newProjectingSessions(sid)
	seedLongConversation(t, sess, sid, 30, "and then?")
	lc := &strictLLM{limit: window}
	e := newEngine(t, &stubApps{app: realDispatchApp()}, sess, lc)
	e.ModelWindowLookup = func(string) int { return window }
	run := func() {
		t.Helper()
		if _, err := e.Run(context.Background(), runtime.TurnInput{AppID: "rt3-app", SessionID: sid, UserID: "u"}); err != nil {
			t.Fatalf("%v (requests of %v tokens)", err, lc.sizes)
		}
	}
	run()
	seedLongConversation(t, sess, sid, 8, "and the deposit?")
	run()
	t.Logf("requests: %v", lc.sizes)
	if len(lc.sizes) != 2 {
		t.Fatalf("the provider's count shows the request is too long before it is sent, got requests of %v tokens", lc.sizes)
	}
}
