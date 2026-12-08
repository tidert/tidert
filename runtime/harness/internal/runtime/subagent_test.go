package runtime_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	dgruntime "github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

type multiProjecting struct {
	mu     sync.Mutex
	states map[string]*sessionstore.SessionState
	seqs   map[string]uint64
}

func newMultiProjecting() *multiProjecting {
	return &multiProjecting{
		states: map[string]*sessionstore.SessionState{},
		seqs:   map[string]uint64{},
	}
}

func (m *multiProjecting) stateLocked(sid string) *sessionstore.SessionState {
	st := m.states[sid]
	if st == nil {
		st = sessionstore.NewSessionState(sid)
		m.states[sid] = st
	}
	return st
}

func (m *multiProjecting) State(sid string) (*sessionstore.SessionState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stateLocked(sid), nil
}

func (m *multiProjecting) AppendDurable(_ context.Context, ev sessionstore.Event) (uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seqs[ev.SessionID]++
	ev.Seq = m.seqs[ev.SessionID]
	if ev.TsUnixNano == 0 {
		ev.TsUnixNano = time.Now().UnixNano()
	}
	sessionstore.Apply(m.stateLocked(ev.SessionID), &ev)
	return ev.Seq, nil
}

func (m *multiProjecting) Append(ctx context.Context, ev sessionstore.Event) (uint64, error) {
	return m.AppendDurable(ctx, ev)
}

func TestRunSubAgent_IsolatedFromParent(t *testing.T) {
	app := secApp("ma-app", &schema.CapabilitiesConfig{DefaultPolicy: schema.CapAuto}, nil)
	sess := newMultiProjecting()

	if _, err := sess.AppendDurable(context.Background(), sessionstore.Event{
		Type: sessionstore.EventUserMessage, SessionID: "parent-sess", AppID: "ma-app", UserID: "u",
		Message: &sessionstore.MessagePayload{Role: "user", Parts: []sessionstore.MessagePart{
			{Type: sessionstore.PartTypeText, Text: "PARENT_SECRET_HISTORY_42"},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	lc := &stubLLM{resp: &llm.ChatResponse{Content: "SUBRESULT", Model: "m",
		Usage: llm.Usage{PromptTokens: 7, CompletionTokens: 2, TotalTokens: 9}}}
	e := newEngine(t, &stubApps{app: app}, sess, lc)

	res, err := e.RunSubAgent(context.Background(), dgruntime.SubAgentSpec{
		AppID:         "ma-app",
		ParentSession: "parent-sess",
		UserID:        "u",
		AgentID:       "main",
		Task:          "summarize the project",
		MemorySeed:    "goal: ship the multi-agent system",
	})
	if err != nil {
		t.Fatalf("RunSubAgent: %v", err)
	}

	if res.Status != "completed" {
		t.Errorf("status = %q, want completed (err=%q)", res.Status, res.Error)
	}
	if res.Content != "SUBRESULT" {
		t.Errorf("content = %q, want SUBRESULT", res.Content)
	}
	if res.AgentID != "main" {
		t.Errorf("agent id = %q, want main", res.AgentID)
	}
	if !strings.HasPrefix(res.RunID, "main#") {
		t.Errorf("run id = %q, want main#... prefix", res.RunID)
	}
	if res.Session != "parent-sess::agent::"+res.RunID {
		t.Errorf("session = %q, want isolated sub-session under the parent", res.Session)
	}

	if lc.got == nil {
		t.Fatal("LLM not called for the sub-agent")
	}
	var sawTask, sawSeed, leaked bool
	for _, mm := range lc.got.Messages {
		text := mm.Content
		for _, p := range mm.Parts {
			text += p.Text
		}
		if strings.Contains(text, "summarize the project") {
			sawTask = true
		}
		if strings.Contains(text, "ship the multi-agent system") {
			sawSeed = true
		}
		if strings.Contains(text, "PARENT_SECRET_HISTORY_42") {
			leaked = true
		}
	}
	if leaked {
		t.Error("ISOLATION BREACH: the sub-agent saw the parent's history")
	}
	if !sawTask {
		t.Error("sub-agent must see its task")
	}
	if !sawSeed {
		t.Error("sub-agent must see its read-only memory seed")
	}

	pst, _ := sess.State("parent-sess")
	for _, msg := range pst.Snapshot().Messages {
		if msg.Role == "assistant" && msg.Content == "SUBRESULT" {
			t.Error("sub-agent result leaked into the parent session")
		}
	}
}

func TestRunSubAgent_ForkInheritsParent(t *testing.T) {
	app := secApp("fork-app", &schema.CapabilitiesConfig{DefaultPolicy: schema.CapAuto}, nil)
	sess := newMultiProjecting()

	if _, err := sess.AppendDurable(context.Background(), sessionstore.Event{
		Type: sessionstore.EventUserMessage, SessionID: "parent-fork", AppID: "fork-app", UserID: "u",
		Message: &sessionstore.MessagePayload{Role: "user", Parts: []sessionstore.MessagePart{
			{Type: sessionstore.PartTypeText, Text: "PARENT_FACT_BANANE42"},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	lc := &stubLLM{resp: &llm.ChatResponse{Content: "FORKRESULT", Model: "m"}}
	e := newEngine(t, &stubApps{app: app}, sess, lc)

	res, err := e.RunSubAgent(context.Background(), dgruntime.SubAgentSpec{
		AppID:          "fork-app",
		ParentSession:  "parent-fork",
		UserID:         "u",
		AgentID:        "main",
		Task:           "continue the work",
		InheritContext: true,
	})
	if err != nil {
		t.Fatalf("RunSubAgent(fork): %v", err)
	}
	if res.Status != "completed" || res.Content != "FORKRESULT" {
		t.Fatalf("status=%q content=%q err=%q", res.Status, res.Content, res.Error)
	}

	if res.Session == "parent-fork" || !strings.Contains(res.Session, "::agent::") {
		t.Errorf("fork must run in an isolated sub-session, got %q", res.Session)
	}

	if lc.got == nil {
		t.Fatal("LLM not called for the fork")
	}
	var sawFact, sawTask bool
	for _, mm := range lc.got.Messages {
		text := mm.Content
		for _, p := range mm.Parts {
			text += p.Text
		}
		if strings.Contains(text, "PARENT_FACT_BANANE42") {
			sawFact = true
		}
		if strings.Contains(text, "continue the work") {
			sawTask = true
		}
	}
	if !sawFact {
		t.Error("FORK BROKEN: the sub-agent did NOT inherit the parent context")
	}
	if !sawTask {
		t.Error("fork must still see its task")
	}

	pst, _ := sess.State("parent-fork")
	for _, msg := range pst.Snapshot().Messages {
		if msg.Role == "assistant" && msg.Content == "FORKRESULT" {
			t.Error("fork result leaked into the parent session")
		}
	}
}

func TestRunSubAgent_AgentSelectionAndRunID(t *testing.T) {
	app := secApp("ma-app2", &schema.CapabilitiesConfig{DefaultPolicy: schema.CapAuto}, nil)
	app.Definition.Agents = append(app.Definition.Agents, schema.Agent{
		ID: "researcher", Role: "specialist",
		Brain:        schema.Brain{Provider: "openai", Model: "gpt-4o-mini"},
		SystemPrompt: "research",
	})
	sess := newMultiProjecting()
	lc := &stubLLM{resp: &llm.ChatResponse{Content: "done", Model: "m"}}
	e := newEngine(t, &stubApps{app: app}, sess, lc)

	res, err := e.RunSubAgent(context.Background(), dgruntime.SubAgentSpec{
		AppID: "ma-app2", ParentSession: "p", UserID: "u",
		AgentID: "researcher", RunID: "researcher#fixed01", Task: "go",
	})
	if err != nil {
		t.Fatalf("RunSubAgent: %v", err)
	}
	if res.RunID != "researcher#fixed01" {
		t.Errorf("explicit run id must be kept, got %q", res.RunID)
	}
	if lc.got.AgentID != "researcher#fixed01" {
		t.Errorf("the distinct run id must reach the LLM, got %q", lc.got.AgentID)
	}
}
