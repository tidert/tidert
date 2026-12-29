package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/appmgr"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/contextcompact"
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/infrastructure/llm"
)

type concurrencyProbeLLM struct {
	inFlight    atomic.Int32
	maxInFlight atomic.Int32
	calls       atomic.Int32
	delay       time.Duration
	mu          sync.Mutex
	inputs      []string
	reply       string
}

func (p *concurrencyProbeLLM) Chat(_ context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	cur := p.inFlight.Add(1)
	for {
		prev := p.maxInFlight.Load()
		if cur <= prev || p.maxInFlight.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer p.inFlight.Add(-1)
	p.calls.Add(1)
	if len(req.Messages) > 0 {
		p.mu.Lock()
		p.inputs = append(p.inputs, req.Messages[len(req.Messages)-1].Content)
		p.mu.Unlock()
	}
	if p.delay > 0 {
		time.Sleep(p.delay)
	}
	out := p.reply
	if out == "" {
		out = "## KEY FACTS\n- Summary checkpoint preserved.\n\n## MISSION\nKeep going."
	}
	return &llm.ChatResponse{Content: out}, nil
}

func TestSummaryMaintainer_SingleFlightPerSessionNoDuplicateLLMCalls(t *testing.T) {
	bus := newCompactorTestBus(t)
	sid := "sm-single-flight"
	ctx := context.Background()
	text := strings.Repeat("detailed architectural note for compaction pressure ", 180)
	for i := 0; i < 16; i++ {
		role, typ := "user", sessionstore.EventUserMessage
		if i%2 == 1 {
			role, typ = "assistant", sessionstore.EventAssistantMessage
		}
		if _, err := bus.AppendDurable(ctx, sessionstore.Event{
			Type:      typ,
			SessionID: sid,
			AppID:     "app1",
			UserID:    "u1",
			Message:   &sessionstore.MessagePayload{Role: role, Content: fmt.Sprintf("msg-%d: %s", i, text)},
		}); err != nil {
			t.Fatal(err)
		}
	}
	apps := &fakeApps{app: &appmgr.RuntimeApp{Definition: &schema.AppDefinition{
		Agents: []schema.Agent{{Brain: schema.Brain{
			Provider: "fake",
			Model:    "gpt-4o",
			Context:  &schema.ContextConfig{MaxTokens: 20_000, CompressionTrigger: 0.7},
		}}},
	}}}
	probe := &concurrencyProbeLLM{delay: 60 * time.Millisecond}
	c := newContextCompactor(bus, apps, probe, discardLog())
	sm := newSummaryMaintainer(bus, c, probe, discardLog())
	sm.Start(8)
	defer sm.Stop()

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sm.Touch(sid, "")
		}()
	}
	wg.Wait()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if snap := mustSnap(t, bus, sid); snap.PreparedSummary != nil && probe.inFlight.Load() == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if maxConc := probe.maxInFlight.Load(); maxConc > 1 {
		t.Fatalf("summaryMaintainer ran %d concurrent LLM summary calls for the same session, want at most 1", maxConc)
	}
	if snap := mustSnap(t, bus, sid); snap.PreparedSummary == nil || snap.PreparedSummary.CoversSeq == 0 {
		t.Fatalf("expected PreparedSummary to be populated, got %+v", snap.PreparedSummary)
	}
}

func TestTreeBuilder_FailedNodeDoesNotWedgeLaterSpans(t *testing.T) {
	bus := newCompactorTestBus(t)
	sid := "tree-no-wedge"
	seedWithApp(t, bus, sid, "app1", 90)

	var failedLevel2 atomic.Int32
	summarizer := func(_ context.Context, _ string, _ string, system, _ string, _ int) (string, string, error) {
		// Simulate transient/permanent failure on higher-level merge prompt while leaf spans succeed.
		if strings.Contains(system, "summaries, in order") {
			failedLevel2.Add(1)
			return "", "", errors.New("simulated merge timeout")
		}
		return "dense leaf summary keeping concrete facts", "gpt-4o", nil
	}
	b := newTreeBuilder(bus, summarizer, discardLog(), treeTestSettings(), 2)
	defer b.Stop()

	b.Touch(sid, "")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(mustSnap(t, bus, sid).TreeNodes) >= 4 && failedLevel2.Load() > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	nodesBefore := len(mustSnap(t, bus, sid).TreeNodes)
	if nodesBefore < 4 {
		t.Fatalf("expected leaf tree nodes to succeed despite merge failure, got %d nodes", nodesBefore)
	}

	// Add 30 more messages and ensure new leaf spans are NOT wedged behind the failed Level-2 merge node.
	seedWithApp(t, bus, sid, "app1", 30)
	b.Touch(sid, "")
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(mustSnap(t, bus, sid).TreeNodes) > nodesBefore {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if nodesAfter := len(mustSnap(t, bus, sid).TreeNodes); nodesAfter <= nodesBefore {
		t.Fatalf("treeBuilder wedged on earlier failed merge node: nodesBefore=%d nodesAfter=%d", nodesBefore, nodesAfter)
	}
}

func TestCompactor_RejectsShallowStalePreparedSummaryAndDeltaBridgesOverLimit(t *testing.T) {
	bus := newCompactorTestBus(t)
	sid := "stale-prepared-delta"
	ctx := context.Background()
	chunk := strings.Repeat("alpha beta gamma delta ", 160) // ~650-800 tokens each
	for i := 1; i <= 20; i++ {
		role, typ := "user", sessionstore.EventUserMessage
		if i%2 == 0 {
			role, typ = "assistant", sessionstore.EventAssistantMessage
		}
		content := fmt.Sprintf("turn-%02d: %s", i, chunk)
		if i == 1 {
			content = "turn-01 foundational secret codeword ZIRCON-4491 and port 18920. " + chunk
		}
		if _, err := bus.AppendDurable(ctx, sessionstore.Event{
			Type:      typ,
			SessionID: sid,
			AppID:     "app1",
			UserID:    "u1",
			Message:   &sessionstore.MessagePayload{Role: role, Content: content},
		}); err != nil {
			t.Fatal(err)
		}
	}

	apps := &fakeApps{app: &appmgr.RuntimeApp{Definition: &schema.AppDefinition{
		Agents: []schema.Agent{{Brain: schema.Brain{
			Provider: "fake",
			Model:    "gpt-4o",
			Context:  &schema.ContextConfig{MaxTokens: 20_000, CompressionTrigger: 0.75},
		}}},
	}}}
	probe := &concurrencyProbeLLM{
		reply: "## KEY FACTS\n- Merged delta checkpoint.\n\n## MISSION\nContinue build.",
	}
	c := newContextCompactor(bus, apps, probe, discardLog())
	c.nonBlocking = true
	var prepareTriggered atomic.Int32
	c.prepare = func(string, string) { prepareTriggered.Add(1) }

	snap0 := mustSnap(t, bus, sid)
	// Inject a shallow PreparedSummary covering only the first 4 of 20 messages (frees >10% limit,
	// yet leaves total context >80% of trigger while 14+ messages are droppable).
	stalePrepared := contextcompact.FrameSummary("## KEY FACTS\n- Foundational codeword ZIRCON-4491 on port 18920.\n\n## MISSION\nInitial setup.")
	injectPrepared(t, bus, sid, stalePrepared, snap0.Messages[3].Seq)

	// 1. Hot-path threshold (Measured < Limit): must reject shallow stale cut and trigger background refresh instead of thrashing.
	hotBelowLimit := contextcompact.WithCause(
		contextcompact.WithHotPath(ctx),
		contextcompact.Cause{Reason: contextcompact.CauseThreshold, Measured: 14_200, Trigger: 11_900, Limit: 15_904},
	)
	if err := c.CompactSession(hotBelowLimit, sid, "summarize", 2); err != nil {
		t.Fatal(err)
	}
	if afterHot := mustSnap(t, bus, sid); afterHot.ContextCompaction != nil {
		t.Fatalf("expected shallow stale PreparedSummary leaving >75%% of trigger to be deferred on hot path, got cutoff=%d", afterHot.ContextCompaction.CutoffSeq)
	}
	if prepareTriggered.Load() == 0 {
		t.Fatal("expected rejecting stale PreparedSummary on hot path to trigger background prepare")
	}

	// 2. Over-limit synchronous compaction: must bridge from PreparedSummary (summarizing ONLY messages after CoversSeq)
	// AND carry forward ZIRCON-4491 into the final deep summary.
	overLimit := contextcompact.WithCause(
		contextcompact.WithHotPath(ctx),
		contextcompact.Cause{Reason: contextcompact.CauseThreshold, Measured: 16_500, Trigger: 11_900, Limit: 15_904},
	)
	if err := c.CompactSession(overLimit, sid, "summarize", 2); err != nil {
		t.Fatal(err)
	}
	finalSnap := mustSnap(t, bus, sid)
	if finalSnap.ContextCompaction == nil || finalSnap.ContextCompaction.CutoffSeq <= snap0.Messages[10].Seq {
		t.Fatalf("expected deep compaction past message 11, got %+v", finalSnap.ContextCompaction)
	}
	if !strings.Contains(finalSnap.ContextCompaction.Summary, "ZIRCON-4491") {
		t.Fatalf("expected foundational KEY FACT ZIRCON-4491 from PreparedSummary base to survive delta bridge:\n%s", finalSnap.ContextCompaction.Summary)
	}
	probe.mu.Lock()
	inputs := append([]string(nil), probe.inputs...)
	probe.mu.Unlock()
	if len(inputs) == 0 || strings.Contains(inputs[0], "turn-02:") {
		t.Fatalf("expected delta bridge to skip already-summarized turn-02 and start after CoversSeq; got input:\n%.400s", strings.Join(inputs, "\n"))
	}
}
