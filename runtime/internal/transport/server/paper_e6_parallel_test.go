package server

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

type e6Echo struct {
	mu    sync.Mutex
	seen  []string
	alive int
	peak  int
	gate  chan struct{}
}

func (e *e6Echo) Chat(ctx context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	e.mu.Lock()
	e.alive++
	if e.alive > e.peak {
		e.peak = e.alive
	}
	e.mu.Unlock()
	<-e.gate
	body := req.Messages[len(req.Messages)-1].Content
	_, after, _ := strings.Cut(body, "<TARGET_BLOCK>\n")
	target, _, _ := strings.Cut(after, "</TARGET_BLOCK>")
	e.mu.Lock()
	e.seen = append(e.seen, body)
	e.alive--
	e.mu.Unlock()
	return &llm.ChatResponse{Content: "S[" + strings.TrimSpace(target) + "]"}, nil
}

func TestPaperE6_ParallelBlocksCoverEveryLineOnceInOrder(t *testing.T) {
	var lines []string
	for i := 0; i < 23; i++ {
		lines = append(lines, "line-"+strings.Repeat("x", i%5)+string(rune('a'+i)))
	}
	transcript := strings.Join(lines, "\n") + "\n"
	blocks := e6Blocks(transcript, 4)
	if len(blocks) != 4 {
		t.Fatalf("%d blocks, want 4", len(blocks))
	}
	if strings.Join(blocks, "") != transcript {
		t.Fatal("the blocks do not rebuild the transcript")
	}
	if one := e6Blocks("only\n", 4); len(one) != 1 {
		t.Fatalf("a one-line transcript gives %d blocks", len(one))
	}

	echo := &e6Echo{gate: make(chan struct{})}
	p := &e6Parallel{inner: echo, blocks: 4}
	done := make(chan *llm.ChatResponse, 1)
	go func() {
		resp, err := p.Chat(context.Background(), &llm.ChatRequest{Messages: []llm.ChatMessage{
			{Role: "system", Content: "prompt"},
			{Role: "user", Content: "Compact the earlier conversation.\n\n" + transcript},
		}})
		if err != nil {
			t.Error(err)
		}
		done <- resp
	}()
	for {
		echo.mu.Lock()
		n := echo.alive
		echo.mu.Unlock()
		if n == 4 {
			break
		}
	}
	close(echo.gate)
	resp := <-done
	if echo.peak != 4 {
		t.Fatalf("%d workers ran together, want 4", echo.peak)
	}
	var want []string
	for _, b := range blocks {
		want = append(want, "S["+strings.TrimSpace(b)+"]")
	}
	if resp.Content != strings.Join(want, "\n\n") {
		t.Fatalf("summaries are not joined in block order:\n%s", resp.Content)
	}
	for _, body := range echo.seen {
		_, after, _ := strings.Cut(body, "<TARGET_BLOCK>\n")
		target, _, _ := strings.Cut(after, "</TARGET_BLOCK>")
		before, _, _ := strings.Cut(body, "<TARGET_BLOCK>\n")
		_, prefix, _ := strings.Cut(before, "\n\n")
		if !strings.HasPrefix(transcript, prefix+target) {
			t.Fatal("a worker did not receive the blocks before its target, in order")
		}
	}
}
