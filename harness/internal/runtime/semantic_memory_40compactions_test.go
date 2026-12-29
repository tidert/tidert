package runtime_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/tidert/tidert/harness/internal/runtime"
	"github.com/tidert/tidert/harness/internal/runtime/context/wiring"
	"github.com/tidert/tidert/runtime/pkg/harness/llm"
	"github.com/tidert/tidert/runtime/pkg/harness/sessionstore"
)

func TestEngine_After45CompactionsAutomaticSemanticRecallAndPostCompactionToolsPreserveKVCache(t *testing.T) {
	sid := "engine-45-compactions"
	sess := newProjectingSessions(sid)
	ctx := context.Background()

	// Pre-compaction check: when HistoryAfterCompactionOnly is active and CutoffSeq == 0,
	// search_history / read_history must NOT bloat the tool list.
	addUser(t, sess, sid, "Diagnostic initial: /dev/nvme0n1p2 468G, 10G free (98%).")
	addUser(t, sess, sid, "Facturation: 15 000 XAF via Orange Money. Contact: paul.mbathe@nzela.ai")

	var preCompactTools []string
	probeLLM := &recallLLM{ceilingLLM: ceilingLLM{lastAsk: "?"}}
	makeEng := func(rec runtime.Recaller) *runtime.Engine {
		e := newEngine(t, &stubApps{app: realDispatchApp()}, sess, probeLLM)
		e.Context = wiring.New(realDispatchActionsSource{})
		e.ModelWindowLookup = func(string) int { return 120_000 }
		e.PromptCounter = &fakeTokenizer{}
		e.HistoryRecall = true
		e.HistoryAfterCompactionOnly = true
		e.RecallMaxHits = 8
		e.RecallShare = 0.05
		e.RecallMaxBytes = 8000
		e.RecallTotalMaxBytes = 20000
		e.RecallToolMaxBytes = 2400
		e.RecallOnTools = true
		e.Recall = rec
		return e
	}

	// Capture offered tools via custom wrapper before any compaction.
	type toolCaptureLLM struct {
		*recallLLM
		offered [][]string
	}
	capLLM := &toolCaptureLLM{recallLLM: probeLLM}
	engPre := newEngine(t, &stubApps{app: realDispatchApp()}, sess, &funcChatLLM{fn: func(ctx context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
		var names []string
		for _, tl := range req.Tools {
			names = append(names, tl.Name)
		}
		capLLM.offered = append(capLLM.offered, names)
		return capLLM.recallLLM.Chat(ctx, req)
	}})
	engPre.Context = wiring.New(realDispatchActionsSource{})
	engPre.ModelWindowLookup = func(string) int { return 120_000 }
	engPre.HistoryRecall = true
	engPre.HistoryAfterCompactionOnly = true

	if _, err := engPre.Run(ctx, runtime.TurnInput{AppID: "rt3-app", SessionID: sid, UserID: "u"}); err != nil {
		t.Fatal(err)
	}
	if len(capLLM.offered) == 0 || len(capLLM.offered[0]) == 0 {
		t.Fatalf("expected non-empty pre-compaction tool list, got %v", capLLM.offered)
	}
	preCompactTools = capLLM.offered[0]
	for _, tl := range preCompactTools {
		if strings.Contains(tl, "search_history") || strings.Contains(tl, "read_history") {
			t.Fatalf("history tools should remain hidden before first compaction, got %v", preCompactTools)
		}
	}

	// Now simulate 45 consecutive compactions pushing CutoffSeq past 450+ events, where each rolling summary
	// overwrites the previous one and keeps only recent Sprint 45 work.
	var lastSeq uint64
	for comp := 1; comp <= 45; comp++ {
		for step := 0; step < 6; step++ {
			addUser(t, sess, sid, fmt.Sprintf("Sprint %d step %d: update UI layout", comp, step))
			s, err := sess.AppendDurable(ctx, sessionstore.Event{
				SessionID: sid,
				AppID:     "rt3-app",
				UserID:    "u",
				Type:      sessionstore.EventAssistantMessage,
				Message:   &sessionstore.MessagePayload{Role: "assistant", Content: fmt.Sprintf("Sprint %d step %d done.", comp, step)},
			})
			if err != nil {
				t.Fatal(err)
			}
			lastSeq = s
		}
		if _, err := sess.AppendDurable(ctx, sessionstore.Event{
			SessionID: sid,
			AppID:     "rt3-app",
			UserID:    "u",
			Type:      sessionstore.EventContextCompacted,
			CtxCompact: &sessionstore.ContextCompactPayload{
				CutoffSeq: lastSeq - 2,
				Strategy:  "summarize",
				Summary:   fmt.Sprintf("## KEY FACTS\n- Sprint %d UI layout finished.", comp),
			},
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Semantic recaller returning Day-1 facts & Episode #4 when queried by meaning after 45 compactions:
	when := time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC).UnixNano()
	semanticRecaller := func(_ string, query string, _ int) ([]runtime.RecallHit, bool) {
		low := strings.ToLower(query)
		switch {
		case strings.Contains(low, "espace") || strings.Contains(low, "materiel"):
			return []runtime.RecallHit{
				{Seq: 1, Time: when, Role: "user", Text: "[2026-01-05 09:00 Mon] user: Diagnostic initial: /dev/nvme0n1p2 468G, 10G free (98%).", Score: 0.9},
			}, true
		case strings.Contains(low, "tarif") || strings.Contains(low, "mobile"):
			return []runtime.RecallHit{
				{Seq: 2, Time: when + 3600e9, Role: "user", Text: "[2026-01-05 10:00 Mon] user: Facturation: 15 000 XAF via Orange Money. Contact: paul.mbathe@nzela.ai", Score: 0.9},
			}, true
		case strings.Contains(low, "colanode") || strings.Contains(low, "collaborative"):
			return []runtime.RecallHit{
				{Seq: 40, Time: when + 7200e9, Role: "episode", Text: "[2026-01-05 11:00 Mon] episode: [episode up to seq 38]\nArchitecture Colanode: Yjs CRDT sur Y.Map 'object'.", Score: 0.88},
			}, true
		}
		return nil, true
	}

	probeLLM.requests = nil
	probeLLM.recalled = nil
	capLLM.offered = nil

	engPost := makeEng(semanticRecaller)
	// Wrap LLM to also capture post-compaction tools while recording requests for KV-cache prefix check.
	engPost.LLM = &funcChatLLM{fn: func(ctx context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
		var names []string
		for _, tl := range req.Tools {
			names = append(names, tl.Name)
		}
		capLLM.offered = append(capLLM.offered, names)
		return probeLLM.Chat(ctx, req)
	}}

	questions := []string{
		"Avons-nous assez d'espace materiel sur la machine ?",
		"Quel etait le tarif et le moyen de reglement mobile ?",
		"Rappelle-moi l'architecture collaborative Colanode ?",
		"Parfait, continuons.",
	}
	for _, q := range questions {
		addUser(t, sess, sid, q)
		if _, err := engPost.Run(ctx, runtime.TurnInput{AppID: "rt3-app", SessionID: sid, UserID: "u"}); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Automatic Turn-Step-0 Semantic Recall (no search tool needed!):
	if len(probeLLM.recalled) < 3 {
		t.Fatalf("expected recalled blocks across turns, got %d", len(probeLLM.recalled))
	}
	if !strings.Contains(probeLLM.recalled[0], "nvme0n1p2") || !strings.Contains(probeLLM.recalled[0], "10G free") {
		t.Fatalf("turn 1 after 45 compactions failed to auto-recall Day-1 disk constraint:\n%s", probeLLM.recalled[0])
	}
	if !strings.Contains(probeLLM.recalled[1], "15 000 XAF") || !strings.Contains(probeLLM.recalled[1], "Orange Money") {
		t.Fatalf("turn 2 after 45 compactions failed to auto-recall Day-1 billing fact:\n%s", probeLLM.recalled[1])
	}
	if !strings.Contains(probeLLM.recalled[2], "episode") || !strings.Contains(probeLLM.recalled[2], "Yjs CRDT") {
		t.Fatalf("turn 3 after 45 compactions failed to auto-recall consolidated Compaction #4 episode:\n%s", probeLLM.recalled[2])
	}

	// 2. Post-compaction history tools automatically exposed and stable across all 4 turns:
	hasSearch, hasRead := false, false
	for _, tl := range capLLM.offered[0] {
		if tl == "memory__search_history" {
			hasSearch = true
		}
		if tl == "memory__read_history" {
			hasRead = true
		}
	}
	if !hasSearch || !hasRead {
		t.Fatalf("expected search_history and read_history auto-enabled after compaction, got %v", capLLM.offered[0])
	}

	// 3. 100% Byte-for-Byte KV Prompt-Cache Prefix Invariance across all 4 post-compaction turns:
	if len(probeLLM.requests) != 4 {
		t.Fatalf("got %d LLM calls, want 4", len(probeLLM.requests))
	}
	for k := 1; k < len(probeLLM.requests); k++ {
		prev, cur := probeLLM.requests[k-1], probeLLM.requests[k]
		if len(cur) < len(prev) {
			t.Fatalf("request %d shorter than request %d", k, k-1)
		}
		for i := range prev {
			if prev[i] != cur[i] {
				t.Fatalf("KV prompt-cache prefix broken at request %d message %d:\nbefore: %.240q\nafter:  %.240q", k, i, prev[i], cur[i])
			}
		}
	}
}

type funcChatLLM struct {
	fn func(ctx context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error)
}

func (f *funcChatLLM) Chat(ctx context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	return f.fn(ctx, req)
}
