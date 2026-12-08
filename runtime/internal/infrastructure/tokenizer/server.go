package tokenizer

import (
	"context"
	"fmt"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/tokencount"
)

type Server struct {
	counter *tokencount.Counter
	readyAt int64
}

func NewServer(c *tokencount.Counter) *Server {
	if c == nil {
		c = tokencount.New()
	}
	return &Server{counter: c, readyAt: time.Now().UnixNano()}
}

func (s *Server) Count(ctx context.Context, req *CountRequest) (*CountResponse, error) {
	if s == nil || s.counter == nil {
		return nil, fmt.Errorf("tokenizer: no counter")
	}
	if req == nil {
		return nil, fmt.Errorf("tokenizer: nil request")
	}
	if len(req.Texts) > MaxBatchSize {
		return nil, fmt.Errorf("tokenizer: batch too large (%d > %d)", len(req.Texts), MaxBatchSize)
	}
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	start := time.Now()
	counts := make([]int, len(req.Texts))
	total := 0
	for i, t := range req.Texts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := s.counter.Count(t, req.Provider, req.Model)
		if err != nil {
			return nil, err
		}
		counts[i] = n
		total += n
	}
	return &CountResponse{
		Counts:    counts,
		Total:     total,
		ElapsedMs: time.Since(start).Milliseconds(),
	}, nil
}

func (s *Server) CountConversation(ctx context.Context, req *CountConversationRequest) (*CountConversationResponse, error) {
	if s == nil || s.counter == nil {
		return nil, fmt.Errorf("tokenizer: no counter")
	}
	if req == nil {
		return nil, fmt.Errorf("tokenizer: nil request")
	}
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	start := time.Now()
	msgs := make([]tokencount.ChatMessage, 0, len(req.System)+len(req.Messages))
	for _, sys := range req.System {
		msgs = append(msgs, tokencount.ChatMessage{Role: "system", Content: sys})
	}
	for _, m := range req.Messages {
		msgs = append(msgs, tokencount.ChatMessage{Role: m.Role, Content: m.Content})
	}
	total, ok := s.counter.CountConversation(req.Model, msgs, req.Tools)
	return &CountConversationResponse{
		Total:     total,
		OK:        ok,
		ElapsedMs: time.Since(start).Milliseconds(),
	}, nil
}

func (s *Server) Info(_ context.Context, _ *InfoRequest) (*InfoResponse, error) {
	if s == nil {
		return nil, fmt.Errorf("tokenizer: nil server")
	}
	return &InfoResponse{ReadyAt: s.readyAt}, nil
}

var _ Service = (*Server)(nil)
