package server

import (
	"context"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

type thinkingModel struct {
	needs int
	asked []int
}

func (m *thinkingModel) Chat(_ context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	m.asked = append(m.asked, *req.MaxTokens)
	if *req.MaxTokens < m.needs {
		return &llm.ChatResponse{Content: "", FinishReason: "length"}, nil
	}
	return &llm.ChatResponse{Content: "handoff summary", FinishReason: "stop"}, nil
}

func TestSummarizer_AReasoningModelGetsRoomToWriteTheSummary(t *testing.T) {
	dropped := []sessionstore.Message{{Role: "user", Content: "hello"}, {Role: "assistant", Content: "hi"}}
	for _, tc := range []struct {
		name  string
		needs int
		calls int
	}{
		{"thinking fits in the headroom", 8192, 1},
		{"thinking needs the retry", 12000, 2},
	} {
		m := &thinkingModel{needs: tc.needs}
		s := &llmSummarizer{client: m, brain: schema.Brain{Provider: "openai", Model: "kimi-k2.7-code"}, sessionID: "s1"}
		out, err := s.Summarize(context.Background(), dropped, 2048)
		if err != nil || out != "handoff summary" || len(m.asked) != tc.calls {
			t.Fatalf("%s: got %q err=%v asked=%v", tc.name, out, err, m.asked)
		}
	}
}

type inlineThinkingModel struct {
	replies []*llm.ChatResponse
	calls   int
}

func (m *inlineThinkingModel) Chat(_ context.Context, _ *llm.ChatRequest) (*llm.ChatResponse, error) {
	r := m.replies[m.calls]
	m.calls++
	return r, nil
}

func TestSummarizer_ReasoningWrittenInsideTheTextNeverBecomesTheSummary(t *testing.T) {
	dropped := []sessionstore.Message{{Role: "user", Content: "hello"}}
	brain := schema.Brain{Provider: "ollama", Model: "qwq"}

	m := &inlineThinkingModel{replies: []*llm.ChatResponse{
		{Content: "<think>The user said hello, I should keep that.</think>\nThe user greeted the assistant.", FinishReason: "stop"},
	}}
	out, err := (&llmSummarizer{client: m, brain: brain, sessionID: "s1"}).Summarize(context.Background(), dropped, 2048)
	if err != nil || out != "The user greeted the assistant." {
		t.Fatalf("only the answer is kept: %q %v", out, err)
	}

	m = &inlineThinkingModel{replies: []*llm.ChatResponse{
		{Content: "<Think>still reasoning when the limit hit", FinishReason: "length"},
		{Content: "<think>done</think>Recap: greeting.", FinishReason: "stop"},
	}}
	out, err = (&llmSummarizer{client: m, brain: brain, sessionID: "s1"}).Summarize(context.Background(), dropped, 2048)
	if err != nil || out != "Recap: greeting." || m.calls != 2 {
		t.Fatalf("a reasoning cut off by the limit counts as no answer and is retried: %q %v calls=%d", out, err, m.calls)
	}
}
