package runtime_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/tidert/tidert/harness/internal/runtime"
	"github.com/tidert/tidert/runtime/pkg/harness/llm"
	"github.com/tidert/tidert/runtime/pkg/harness/sessionstore"
)

type recallLLM struct {
	ceilingLLM
	mu       sync.Mutex
	recalled []string
	requests [][]string
}

func flatten(req *llm.ChatRequest) []string {
	out := make([]string, 0, len(req.Messages))
	for _, m := range req.Messages {
		var b strings.Builder
		b.WriteString(m.Role)
		b.WriteString("|")
		b.WriteString(m.Content)
		for _, p := range m.Parts {
			b.WriteString("|")
			b.WriteString(p.Text)
		}
		for _, tc := range m.ToolCalls {
			b.WriteString("|" + tc.ID + tc.Name)
		}
		b.WriteString("|" + m.ToolCallID)
		out = append(out, b.String())
	}
	return out
}

func (r *recallLLM) Chat(ctx context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	var block string
	for _, m := range req.Messages {
		text := m.Content
		for _, p := range m.Parts {
			text += p.Text
		}
		if i := strings.Index(text, "<recalled>"); i >= 0 {
			block = text[i:]
		}
	}
	r.mu.Lock()
	r.recalled = append(r.recalled, block)
	r.requests = append(r.requests, flatten(req))
	r.mu.Unlock()
	return r.ceilingLLM.Chat(ctx, req)
}

func TestPromptRecall_AnOldFactOutOfViewComesBackVerbatimUnderTheCeiling(t *testing.T) {
	const window = 40_000
	limit := window - 4096
	sid := "sess-recall"
	sess := newProjectingSessions(sid)
	fact := "The warehouse door code is 7319 and the key is with Ines."
	if _, err := sess.AppendDurable(context.Background(), sessionstore.Event{SessionID: sid, AppID: "rt3-app", UserID: "u", Type: sessionstore.EventUserMessage,
		Message: &sessionstore.MessagePayload{Role: "user", Parts: []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: fact}}}}); err != nil {
		t.Fatal(err)
	}
	ask := "what is the warehouse door code again?"
	seedLongConversation(t, sess, sid, 300, ask)

	var queries []string
	lc := &recallLLM{ceilingLLM: ceilingLLM{lastAsk: ask}}
	e := newEngine(t, &stubApps{app: realDispatchApp()}, sess, lc)
	e.ModelWindowLookup = func(string) int { return window }
	e.PromptCounter = &fakeTokenizer{}
	e.RecallMaxHits, e.RecallShare, e.RecallMaxBytes = 4, 0.1, 8000
	e.Recall = func(sessionID, query string, k int) ([]runtime.RecallHit, bool) {
		queries = append(queries, query)
		return []runtime.RecallHit{
			{Seq: 1, Role: "user", Text: "[2026-03-01 09:00 Sun] user: " + fact, Score: 3},
			{Seq: 99999, Role: "user", Text: "not in the log but would be in view", Score: 1},
		}, true
	}
	if _, err := e.Run(context.Background(), runtime.TurnInput{AppID: "rt3-app", SessionID: sid, UserID: "u"}); err != nil {
		t.Fatal(err)
	}
	if len(lc.sizes) == 0 {
		t.Fatal("the model was never called")
	}
	for i, n := range lc.sizes {
		if n > limit {
			t.Fatalf("call %d sent %d tokens with recall, above the limit of %d", i, n, limit)
		}
	}
	if len(queries) == 0 || !strings.Contains(queries[0], ask) {
		t.Fatalf("recall was not asked with the user's message: %q", queries)
	}
	got := lc.recalled[0]
	if !strings.Contains(got, fact) || !strings.Contains(got, "[seq 1 ") {
		t.Fatalf("the first-day fact did not come back verbatim with its seq:\n%s", got)
	}
	if strings.Contains(got, "[2026-03-01 09:00 Sun] user:") {
		t.Fatal("the index header must not be repeated inside the quote")
	}
}

func TestPromptRecall_NoMessageLeavesTheViewToMakeRoomForARecall(t *testing.T) {
	ask := "and the second one?"
	run := func(sid string, window int) *recallLLM {
		sess := newProjectingSessions(sid)
		seedLongConversation(t, sess, sid, 60, ask)
		lc := &recallLLM{ceilingLLM: ceilingLLM{lastAsk: ask}}
		e := newEngine(t, &stubApps{app: realDispatchApp()}, sess, lc)
		e.ModelWindowLookup = func(string) int { return window }
		e.PromptCounter = &fakeTokenizer{}
		e.RecallMaxHits, e.RecallShare, e.RecallMaxBytes = 4, 0.1, 64_000
		e.Recall = func(string, string, int) ([]runtime.RecallHit, bool) { return nil, true }
		if _, err := e.Run(context.Background(), runtime.TurnInput{AppID: "rt3-app", SessionID: sid, UserID: "u"}); err != nil {
			t.Fatal(err)
		}
		return lc
	}
	whole := run("sess-whole", 1_000_000)
	size := whole.sizes[0]
	tight := run("sess-tight", size+size*12/100+4096)
	if tight.withNote != 0 || tight.sizes[0] != size {
		t.Fatalf("a request of %d tokens under its limit was cut to %d to make room for a recall", size, tight.sizes[0])
	}
}

func TestPromptRecall_NothingIsAddedWhenTheWholeConversationIsInView(t *testing.T) {
	sid := "sess-recall-fits"
	sess := newProjectingSessions(sid)
	ask := "and the second one?"
	seedLongConversation(t, sess, sid, 3, ask)
	lc := &recallLLM{ceilingLLM: ceilingLLM{lastAsk: ask}}
	e := newEngine(t, &stubApps{app: realDispatchApp()}, sess, lc)
	e.ModelWindowLookup = func(string) int { return 200_000 }
	e.RecallMaxHits, e.RecallShare = 4, 0.1
	e.Recall = func(sessionID, query string, k int) ([]runtime.RecallHit, bool) {
		return []runtime.RecallHit{{Seq: 2, Role: "assistant", Text: "noted 0"}}, true
	}
	if _, err := e.Run(context.Background(), runtime.TurnInput{AppID: "rt3-app", SessionID: sid, UserID: "u"}); err != nil {
		t.Fatal(err)
	}
	if lc.recalled[0] != "" {
		t.Fatalf("a passage already in view was recalled again:\n%s", lc.recalled[0])
	}
}

func TestPromptRecall_ARecallThatIsNotReadyNeverDelaysTheTurn(t *testing.T) {
	sid := "sess-recall-cold"
	sess := newProjectingSessions(sid)
	ask := "anything"
	seedLongConversation(t, sess, sid, 300, ask)
	lc := &recallLLM{ceilingLLM: ceilingLLM{lastAsk: ask}}
	e := newEngine(t, &stubApps{app: realDispatchApp()}, sess, lc)
	e.ModelWindowLookup = func(string) int { return 40_000 }
	e.RecallMaxHits, e.RecallShare = 4, 0.1
	e.Recall = func(string, string, int) ([]runtime.RecallHit, bool) { return nil, false }
	if _, err := e.Run(context.Background(), runtime.TurnInput{AppID: "rt3-app", SessionID: sid, UserID: "u"}); err != nil {
		t.Fatal(err)
	}
	if lc.recalled[0] != "" {
		t.Fatal("nothing may be recalled from a memory that is still being built")
	}
}

func TestPromptRecall_TheRecalledBlockStaysTheSameForTheWholeTurn(t *testing.T) {
	sid := "sess-recall-stable"
	sess := newProjectingSessions(sid)
	ask := "what is the door code?"
	seedLongConversation(t, sess, sid, 300, ask)
	lc := &recallLLM{ceilingLLM: ceilingLLM{lastAsk: ask}}
	e := newEngine(t, &stubApps{app: realDispatchApp()}, sess, lc)
	e.ModelWindowLookup = func(string) int { return 40_000 }
	e.RecallMaxHits, e.RecallShare, e.RecallMaxBytes = 8, 0.1, 8000
	calls := 0
	e.Recall = func(string, string, int) ([]runtime.RecallHit, bool) {
		calls++
		return []runtime.RecallHit{{Seq: uint64(calls), Role: "user", Text: fmt.Sprintf("version %d of the ranking", calls)}}, true
	}
	for range 3 {
		if _, err := e.Run(context.Background(), runtime.TurnInput{AppID: "rt3-app", SessionID: sid, UserID: "u"}); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("the memory was searched %d times for the same user message", calls)
	}
	for i, b := range lc.recalled {
		if b != lc.recalled[0] || !strings.Contains(b, "version 1") {
			t.Fatalf("call %d sent a different recalled block, which breaks the provider's prompt cache:\n%s", i, b)
		}
	}
}

func addUser(t *testing.T, sess *projectingSessions, sid, text string) {
	t.Helper()
	if _, err := sess.AppendDurable(context.Background(), sessionstore.Event{SessionID: sid, AppID: "rt3-app", UserID: "u", Type: sessionstore.EventUserMessage,
		Message: &sessionstore.MessagePayload{Role: "user", Parts: []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: text}}}}); err != nil {
		t.Fatal(err)
	}
}

func TestPromptRecall_EachRequestStartsWithThePreviousOneByteForByte(t *testing.T) {
	sid := "sess-recall-prefix"
	sess := newProjectingSessions(sid)
	addUser(t, sess, sid, "The warehouse door code is 7319.")
	seedLongConversation(t, sess, sid, 10, "ok")
	if _, err := sess.AppendDurable(context.Background(), sessionstore.Event{SessionID: sid, Type: sessionstore.EventContextCompacted,
		CtxCompact: &sessionstore.ContextCompactPayload{CutoffSeq: 15, Strategy: "summarize", Summary: "earlier: notes about deliveries"}}); err != nil {
		t.Fatal(err)
	}
	recaller := func(sessionID, query string, k int) ([]runtime.RecallHit, bool) {
		switch {
		case strings.Contains(query, "door"):
			return []runtime.RecallHit{{Seq: 1, Role: "user", Text: "The warehouse door code is 7319."}}, true
		case strings.Contains(query, "invoice"):
			return []runtime.RecallHit{{Seq: 1, Role: "user", Text: "The warehouse door code is 7319."}, {Seq: 4, Role: "assistant", Text: "noted 1: the invoice amount"}}, true
		}
		return nil, true
	}
	lc := &recallLLM{ceilingLLM: ceilingLLM{lastAsk: "?"}}
	newEng := func() *runtime.Engine {
		e := newEngine(t, &stubApps{app: realDispatchApp()}, sess, lc)
		e.ModelWindowLookup = func(string) int { return 200_000 }
		e.RecallMaxHits, e.RecallShare, e.RecallMaxBytes = 8, 0.1, 16000
		e.Recall = recaller
		return e
	}
	e := newEng()
	for _, ask := range []string{"what is the door code?", "and the invoice?", "thanks"} {
		addUser(t, sess, sid, ask)
		if _, err := e.Run(context.Background(), runtime.TurnInput{AppID: "rt3-app", SessionID: sid, UserID: "u"}); err != nil {
			t.Fatal(err)
		}
	}
	addUser(t, sess, sid, "one more thing")
	if _, err := newEng().Run(context.Background(), runtime.TurnInput{AppID: "rt3-app", SessionID: sid, UserID: "u"}); err != nil {
		t.Fatal(err)
	}
	if len(lc.requests) != 4 {
		t.Fatalf("%d calls, want 4", len(lc.requests))
	}
	for k := 1; k < len(lc.requests); k++ {
		prev, cur := lc.requests[k-1], lc.requests[k]
		if len(cur) < len(prev) {
			t.Fatalf("call %d is shorter than call %d", k, k-1)
		}
		for i := range prev {
			if prev[i] != cur[i] {
				t.Fatalf("call %d changed message %d of call %d, which invalidates the provider's prompt cache:\nbefore: %.300q\nafter:  %.300q", k, i, k-1, prev[i], cur[i])
			}
		}
	}
	if n := sess.recalledBlocks(); n != 2 {
		t.Fatalf("%d recalled blocks recorded in the log, want 2 (door, invoice)", n)
	}
	for _, ev := range sess.events {
		if ev.Type == sessionstore.EventContextRecalled && ev.Recall != nil && (ev.Recall.Outcome == "" || (ev.Recall.Text != "") != (ev.Recall.Outcome == "injected")) {
			t.Fatalf("every memory search is recorded with what became of it: %+v", ev.Recall)
		}
	}
	last := strings.Join(lc.requests[3], "\n")
	if strings.Count(last, "[seq 1 ") != 1 {
		t.Fatal("a passage already visible in an earlier block was recalled again")
	}
	if !strings.Contains(last, "[seq 4 ") {
		t.Fatal("the second block should hold only the new passage")
	}
}

func TestPromptRecall_APassageFromAnEarlierConversationIsQuotedWithItsDateOnceAndKeepsTheCache(t *testing.T) {
	sid := "sess-recall-scope"
	sess := newProjectingSessions(sid)
	when := int64(1_780_000_000_000_000_000)
	recaller := func(sessionID, query string, k int) ([]runtime.RecallHit, bool) {
		if strings.Contains(query, "dog") {
			return []runtime.RecallHit{
				{Session: "earlier-chat", Seq: 9000, Time: when, Role: "user", Text: "My dog Pistache is allergic to chicken."},
				{Session: "earlier-chat", Seq: 9002, Time: when + 60e9, Role: "assistant", Text: "Noted: no chicken for Pistache."},
			}, true
		}
		return nil, true
	}
	lc := &recallLLM{ceilingLLM: ceilingLLM{lastAsk: "?"}}
	e := newEngine(t, &stubApps{app: realDispatchApp()}, sess, lc)
	e.ModelWindowLookup = func(string) int { return 200_000 }
	e.RecallMaxHits, e.RecallShare, e.RecallMaxBytes = 8, 0.1, 16000
	e.Recall = recaller
	for _, ask := range []string{"what can my dog eat?", "and treats for the dog?"} {
		addUser(t, sess, sid, ask)
		if _, err := e.Run(context.Background(), runtime.TurnInput{AppID: "rt3-app", SessionID: sid, UserID: "u"}); err != nil {
			t.Fatal(err)
		}
	}
	first := strings.Join(lc.requests[0], "\n")
	if !strings.Contains(first, "[earlier conversation · 2026-05-28 20:26 · user] My dog Pistache is allergic to chicken.") {
		t.Fatalf("a passage of another conversation must be quoted with its date and no seq of this one:\n%s", lc.recalled[0])
	}
	if strings.Contains(first, "[seq 9000") {
		t.Fatal("a seq of another conversation must never be shown as a seq of this one")
	}
	if strings.Index(first, "allergic to chicken") > strings.Index(first, "no chicken for Pistache") {
		t.Fatal("passages of earlier conversations come in the order they were said")
	}
	second := strings.Join(lc.requests[1], "\n")
	if strings.Count(second, "allergic to chicken") != 1 {
		t.Fatal("a passage of an earlier conversation already quoted must not be quoted again")
	}
	if n := sess.recalledBlocks(); n != 1 {
		t.Fatalf("%d recalled blocks recorded, want 1", n)
	}
	for i := range lc.requests[0] {
		if lc.requests[0][i] != lc.requests[1][i] {
			t.Fatalf("the second call changed message %d of the first, which breaks the prompt cache", i)
		}
	}
}

func TestPromptRecall_GiantMultiChunkToolDumpNeverCrowdsOutEarlyUserFact(t *testing.T) {
	sid := "sess-recall-tool-diversity"
	sess := newProjectingSessions(sid)
	earlyFact := "Initial constraint from seq 1: admin email is paul.mbathe@nzela.ai on port 18920."
	addUser(t, sess, sid, earlyFact)
	ask := "what was the admin email and port?"
	seedLongConversation(t, sess, sid, 60, ask)
	if _, err := sess.AppendDurable(context.Background(), sessionstore.Event{
		SessionID: sid,
		Type:      sessionstore.EventContextCompacted,
		CtxCompact: &sessionstore.ContextCompactPayload{
			CutoffSeq: 50,
			Strategy:  "summarize",
			Summary:   "earlier setup notes",
		},
	}); err != nil {
		t.Fatal(err)
	}
	addUser(t, sess, sid, ask)

	lc := &recallLLM{ceilingLLM: ceilingLLM{lastAsk: ask}}
	e := newEngine(t, &stubApps{app: realDispatchApp()}, sess, lc)
	e.ModelWindowLookup = func(string) int { return 80_000 }
	e.PromptCounter = &fakeTokenizer{}
	e.RecallMaxHits, e.RecallShare, e.RecallMaxBytes = 5, 0.1, 8000
	e.Recall = func(sessionID, query string, k int) ([]runtime.RecallHit, bool) {
		var hits []runtime.RecallHit
		for part := 0; part < 12; part++ {
			hits = append(hits, runtime.RecallHit{
				Seq:   40,
				Part:  part,
				Role:  "tool",
				Text:  fmt.Sprintf("verbose bash log chunk %d mentioning port and email keywords", part),
				Score: 100 - float64(part),
			})
		}
		hits = append(hits, runtime.RecallHit{
			Seq:   1,
			Part:  0,
			Role:  "user",
			Text:  earlyFact,
			Score: 10,
		})
		return hits, true
	}
	if _, err := e.Run(context.Background(), runtime.TurnInput{AppID: "rt3-app", SessionID: sid, UserID: "u"}); err != nil {
		t.Fatal(err)
	}
	if len(lc.recalled) == 0 || !strings.Contains(lc.recalled[0], "paul.mbathe@nzela.ai") {
		t.Fatalf("early user fact at seq=1 was crowded out by multi-chunk tool dump:\n%s", strings.Join(lc.recalled, "\n"))
	}
	if cnt := strings.Count(lc.recalled[0], "verbose bash log chunk"); cnt > 3 {
		t.Fatalf("expected single tool message to occupy at most 3 recall slots, got %d:\n%s", cnt, lc.recalled[0])
	}
}

func TestPromptRecall_MultiPartChunkNeverBlocksSiblingPartsDuplicatesAreFilteredAndUserQuestionsNeverStarve(t *testing.T) {
	sid := "sess-recall-multipart-no-starve"
	sess := newProjectingSessions(sid)

	// Pre-compaction messages at seq 1..3:
	addUser(t, sess, sid, "analyze nzela.dev, digitorn.ai, and tidert.com")
	seedLongConversation(t, sess, sid, 20, "ack")
	if _, err := sess.AppendDurable(context.Background(), sessionstore.Event{
		SessionID: sid,
		Type:      sessionstore.EventContextCompacted,
		CtxCompact: &sessionstore.ContextCompactPayload{
			CutoffSeq: 20,
			Strategy:  "summarize",
			Summary:   "earlier site reviews compacted",
		},
	}); err != nil {
		t.Fatal(err)
	}

	dupEpisodeText := "Consolidated episode recap: authentication runs via id.nzela.dev OIDC PKCE."
	digitornPart0 := "Digitorn slogans: One person. A team of AI agents. One workspace. / You approve, it delivers."
	digitornPart1 := "Digitorn anti-assistant table: Attend votre message vs Demarre chaque matin. Agent: Sarah."
	digitornPart2 := "Observation finale: Digitorn rappelle l'approche agentique de nzela.dev."
	tidertPart0 := "TideRT hero tagline on tidert.com: A framework gives you the loop. Production needs the rest."
	tidertPart2 := "Stack table: Nzela Code (nzela.dev) runs atop TideRT (tidert.com)."

	lc := &recallLLM{ceilingLLM: ceilingLLM{lastAsk: "?"}}
	e := newEngine(t, &stubApps{app: realDispatchApp()}, sess, lc)
	e.ModelWindowLookup = func(string) int { return 100_000 }
	e.PromptCounter = &fakeTokenizer{}
	// Tight cumulative cap (1800 bytes / 1.5% share) so Turn 1 + Turn 2 saturate the nominal pool,
	// proving that Turn 3 and Turn 4 direct user questions STILL recall via the guaranteed user floor!
	e.RecallMaxHits, e.RecallShare, e.RecallMaxBytes = 8, 0.015, 1400
	e.RecallTotalMaxBytes = 1800

	e.Recall = func(_, query string, _ int) ([]runtime.RecallHit, bool) {
		switch {
		case strings.Contains(query, "nzela.dev"):
			return []runtime.RecallHit{
				{Seq: 2, Part: 0, Role: "assistant", Text: "Nzela positioning: AI gateway for developers and apps in Africa. Header: X-Title.", Score: 10},
				// Three identical compaction episodes at different seq numbers: must appear only ONCE!
				{Seq: 12, Part: 0, Role: "episode", Text: dupEpisodeText, Score: 9},
				{Seq: 15, Part: 0, Role: "episode", Text: dupEpisodeText, Score: 8.9},
				{Seq: 18, Part: 0, Role: "episode", Text: dupEpisodeText, Score: 8.8},
				// Trailing parts of multi-part seq=4 (digitorn) and seq=6 (tidert) that happened to mention nzela.dev:
				{Seq: 4, Part: 2, Role: "assistant", Text: digitornPart2, Score: 6},
				{Seq: 6, Part: 2, Role: "assistant", Text: tidertPart2, Score: 5.5},
			}, true
		case strings.Contains(query, "budget filler"):
			return []runtime.RecallHit{
				{Seq: 8, Part: 0, Role: "assistant", Text: strings.Repeat("archived architecture benchmark detail ", 22), Score: 9},
			}, true
		case strings.Contains(query, "digitorn.ai"):
			return []runtime.RecallHit{
				{Seq: 4, Part: 0, Role: "assistant", Text: digitornPart0, Score: 12},
				{Seq: 4, Part: 1, Role: "assistant", Text: digitornPart1, Score: 11},
				{Seq: 4, Part: 2, Role: "assistant", Text: digitornPart2, Score: 7},
			}, true
		case strings.Contains(query, "tidert.com"):
			return []runtime.RecallHit{
				{Seq: 6, Part: 0, Role: "assistant", Text: tidertPart0, Score: 14},
				{Seq: 6, Part: 2, Role: "assistant", Text: tidertPart2, Score: 6},
			}, true
		}
		return nil, true
	}

	questions := []string{
		"what did you read on nzela.dev?",
		"check budget filler notes",
		"on digitorn.ai what were the two slogans, table, and Sarah?",
		"on tidert.com what was the exact hero phrase?",
	}
	for _, q := range questions {
		addUser(t, sess, sid, q)
		if _, err := e.Run(context.Background(), runtime.TurnInput{AppID: "rt3-app", SessionID: sid, UserID: "u"}); err != nil {
			t.Fatal(err)
		}
	}

	if len(lc.requests) != 4 {
		t.Fatalf("got %d LLM calls, want 4", len(lc.requests))
	}

	// 1. Every request must preserve the exact prefix of the previous request (zero KV prompt-cache invalidation).
	for k := 1; k < len(lc.requests); k++ {
		prev, cur := lc.requests[k-1], lc.requests[k]
		for i := range prev {
			if prev[i] != cur[i] {
				t.Fatalf("turn %d mutated message %d of turn %d (prompt-cache break)", k+1, i, k)
			}
		}
	}

	// 2. Duplicate compaction episodes on Turn 1 must be deduplicated to a single entry.
	turn1Req := strings.Join(lc.requests[0], "\n")
	if c := strings.Count(turn1Req, dupEpisodeText); c != 1 {
		t.Fatalf("expected duplicate episode text to appear once on turn 1, got %d:\n%s", c, lc.recalled[0])
	}

	// 3. Turn 3 (digitorn.ai) must recall BOTH Part 0 (slogans) and Part 1 (table + Sarah),
	// even though Part 2 of seq=4 was recalled on Turn 1 AND nominal TotalMaxBytes was saturated on Turn 2!
	finalReq := strings.Join(lc.requests[3], "\n")
	if !strings.Contains(finalReq, digitornPart0) || !strings.Contains(finalReq, digitornPart1) {
		t.Fatalf("expected both Part 0 (slogans) and Part 1 (Sarah) of seq=4 to be recalled on Turn 3:\n%s", finalReq)
	}
	if c := strings.Count(finalReq, digitornPart2); c != 1 {
		t.Fatalf("expected already-recalled Part 2 of seq=4 not to be duplicated, count=%d", c)
	}

	// 4. Turn 4 (tidert.com) must recall Part 0 ("A framework gives you the loop...") without starving on no_room!
	if !strings.Contains(finalReq, tidertPart0) {
		t.Fatalf("expected Part 0 of seq=6 (tidert.com hero tagline) to be recalled on Turn 4 without no_room starvation:\n%s", finalReq)
	}
	if c := strings.Count(finalReq, tidertPart2); c != 1 {
		t.Fatalf("expected already-recalled Part 2 of seq=6 not to be duplicated, count=%d", c)
	}
}
