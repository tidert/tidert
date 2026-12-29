package runtime_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tidert/tidert/harness/internal/runtime"
	"github.com/tidert/tidert/runtime/pkg/harness/llm"
	"github.com/tidert/tidert/runtime/pkg/harness/sessionstore"
)

func TestPromptRecall_AToolResultBringsBackWhatWasSaidAboutItWithoutAsking(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "order.txt"), []byte("Order 4471 for Halden Paper, 12 pallets."), 0o644); err != nil {
		t.Fatal(err)
	}
	sid := "sess-recall-tools"
	sess := newProjectingSessions(sid)
	addUser(t, sess, sid, "Halden Paper asked to deliver only on Tuesdays, gate B.")
	if _, err := sess.AppendDurable(context.Background(), sessionstore.Event{SessionID: sid, Type: sessionstore.EventContextCompacted,
		CtxCompact: &sessionstore.ContextCompactPayload{CutoffSeq: 1, Strategy: "summarize", Summary: "earlier: delivery preferences were discussed"}}); err != nil {
		t.Fatal(err)
	}
	addUser(t, sess, sid, "please process the new order file")

	lc := &stubLLM{responses: []*llm.ChatResponse{
		{ToolCalls: []llm.ChatToolCall{{ID: "call-1", Name: "filesystem.read", Arguments: map[string]any{"path": "order.txt"}}}},
		{Content: "Done."},
	}}
	cb, disp := buildRealBus(t, tmp)
	e := newEngine(t, &stubApps{app: realDispatchApp()}, sess, lc)
	e.Context, e.Dispatcher = cb, disp
	e.ModelWindowLookup = func(string) int { return 200_000 }
	e.RecallMaxHits, e.RecallShare, e.RecallMaxBytes = 8, 0.1, 16000
	e.RecallOnTools, e.RecallToolMaxBytes, e.RecallQueryBytes = true, 4000, 2000
	var queries []string
	e.Recall = func(_, query string, _ int) ([]runtime.RecallHit, bool) {
		queries = append(queries, query)
		if strings.Contains(query, "Halden") {
			return []runtime.RecallHit{{Seq: 1, Role: "user", Text: "Halden Paper asked to deliver only on Tuesdays, gate B."}}, true
		}
		return nil, true
	}
	if _, err := e.Run(context.Background(), runtime.TurnInput{AppID: "rt3-app", SessionID: sid, UserID: "u"}); err != nil {
		t.Fatal(err)
	}
	if lc.calls != 2 {
		t.Fatalf("%d model calls, want 2", lc.calls)
	}
	var tool *llm.ChatMessage
	for i, m := range lc.allGots[1].Messages {
		if m.Role == "tool" {
			tool = &lc.allGots[1].Messages[i]
		}
	}
	if tool == nil {
		t.Fatal("no tool result in the second call")
	}
	text := tool.Content
	for _, p := range tool.Parts {
		text += p.Text
	}
	if !strings.Contains(text, "Order 4471") || !strings.Contains(text, "only on Tuesdays, gate B") || !strings.Contains(text, "<recalled>") {
		t.Fatalf("the tool result must carry, after its own text, what was said earlier about Halden:\n%s", text)
	}
	if strings.Index(text, "Order 4471") > strings.Index(text, "<recalled>") {
		t.Fatal("the result itself comes first, the memory after it")
	}
	if len(queries) < 2 || !strings.Contains(queries[len(queries)-1], "filesystem.read") {
		t.Fatalf("the query for a tool result names the tool and its arguments: %q", queries)
	}
	if n := sess.recalledBlocks(); n != 1 {
		t.Fatalf("%d recalled blocks recorded, want 1 (attached to the tool result)", n)
	}
	first, second := lc.allGots[0].Messages, lc.allGots[1].Messages
	for i := range first {
		if first[i].Role != second[i].Role || first[i].Content != second[i].Content {
			t.Fatalf("the second call changed message %d of the first, which breaks the prompt cache", i)
		}
	}
}

func TestPromptRecall_CumulativeCeilingCapsMultiToolRecallSnowballWithoutBreakingPromptCache(t *testing.T) {
	tmp := t.TempDir()
	for i := range 8 {
		name := filepath.Join(tmp, "note_"+string(rune('a'+i))+".txt")
		if err := os.WriteFile(name, []byte("Project reference "+string(rune('A'+i))+" details."), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sid := "sess-recall-cap"
	sess := newProjectingSessions(sid)
	addUser(t, sess, sid, "Earlier project history before compaction.")
	if _, err := sess.AppendDurable(context.Background(), sessionstore.Event{
		SessionID: sid,
		Type:      sessionstore.EventContextCompacted,
		CtxCompact: &sessionstore.ContextCompactPayload{
			CutoffSeq: 1,
			Strategy:  "summarize",
			Summary:   "earlier project history",
		},
	}); err != nil {
		t.Fatal(err)
	}
	addUser(t, sess, sid, "inspect all eight project files sequentially")

	var responses []*llm.ChatResponse
	for i := range 8 {
		responses = append(responses, &llm.ChatResponse{
			ToolCalls: []llm.ChatToolCall{{
				ID:        "call-" + string(rune('a'+i)),
				Name:      "filesystem.read",
				Arguments: map[string]any{"path": "note_" + string(rune('a'+i)) + ".txt"},
			}},
		})
	}
	responses = append(responses, &llm.ChatResponse{Content: "All inspected."})

	lc := &stubLLM{responses: responses}
	cb, disp := buildRealBus(t, tmp)
	e := newEngine(t, &stubApps{app: realDispatchApp()}, sess, lc)
	e.Context, e.Dispatcher = cb, disp
	e.ModelWindowLookup = func(string) int { return 200_000 }
	e.RecallMaxHits, e.RecallShare, e.RecallMaxBytes = 8, 0.05, 1200
	e.RecallTotalMaxBytes = 1500
	e.RecallOnTools, e.RecallToolMaxBytes, e.RecallQueryBytes = true, 700, 1000

	hitCounter := uint64(10)
	e.Recall = func(_, _ string, _ int) ([]runtime.RecallHit, bool) {
		hitCounter++
		return []runtime.RecallHit{{
			Seq:     1,
			Part:    int(hitCounter),
			Session: "prior-" + string(rune('a'+int(hitCounter%26))),
			Role:    "assistant",
			Text:    strings.Repeat("archived context detail ", 16),
		}}, true
	}

	if _, err := e.Run(context.Background(), runtime.TurnInput{AppID: "rt3-app", SessionID: sid, UserID: "u"}); err != nil {
		t.Fatal(err)
	}

	// Verify total recalled text across the final request strictly obeys RecallTotalMaxBytes (1500 bytes),
	// AND every request starts byte-for-byte with the previous request (100% KV prompt-cache preservation).
	lastReq := lc.allGots[len(lc.allGots)-1].Messages
	totalRecalledBytes := 0
	for _, m := range lastReq {
		txt := m.Content
		for _, p := range m.Parts {
			txt += p.Text
		}
		if idx := strings.Index(txt, "<recalled>"); idx >= 0 {
			totalRecalledBytes += len(txt[idx:])
		}
	}
	if totalRecalledBytes == 0 || totalRecalledBytes > e.RecallTotalMaxBytes {
		t.Fatalf("expected cumulative recalled bytes in (0, %d], got %d", e.RecallTotalMaxBytes, totalRecalledBytes)
	}
	for k := 1; k < len(lc.allGots); k++ {
		prev, cur := lc.allGots[k-1].Messages, lc.allGots[k].Messages
		for i := range prev {
			if prev[i].Role != cur[i].Role || prev[i].Content != cur[i].Content {
				t.Fatalf("step %d mutated message %d of step %d (prompt-cache break)", k, i, k-1)
			}
		}
	}

	// Now ask a direct user question whose answer was at seq=1 (the very start of history).
	// Even after tool recalls saturated their 60% sub-budget, the reserved 40% user headroom
	// MUST bring back the seq=1 answer verbatim!
	firstTurnSecret := "Vault code from seq 1 is 9942-OMEGA."
	e.Recall = func(_, query string, _ int) ([]runtime.RecallHit, bool) {
		if strings.Contains(query, "vault code") {
			return []runtime.RecallHit{{Seq: 1, Role: "user", Text: firstTurnSecret}}, true
		}
		return nil, true
	}
	lc.responses = append(lc.responses, &llm.ChatResponse{Content: "9942-OMEGA."})
	addUser(t, sess, sid, "what was the vault code from the very beginning?")
	if _, err := e.Run(context.Background(), runtime.TurnInput{AppID: "rt3-app", SessionID: sid, UserID: "u"}); err != nil {
		t.Fatal(err)
	}
	finalMsgs := lc.allGots[len(lc.allGots)-1].Messages
	foundSecret := false
	for _, m := range finalMsgs {
		txt := m.Content
		for _, p := range m.Parts {
			txt += p.Text
		}
		if strings.Contains(txt, firstTurnSecret) {
			foundSecret = true
			break
		}
	}
	if !foundSecret {
		t.Fatalf("expected user question to recall seq=1 answer verbatim even after tool recall saturation")
	}
}
