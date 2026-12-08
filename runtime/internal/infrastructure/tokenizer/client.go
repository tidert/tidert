package tokenizer

import (
	"context"
	"errors"
	"fmt"
	"time"

	"google.golang.org/grpc"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/worker"
)

type Client struct {
	mgr     *worker.Manager
	kind    worker.Kind
	timeout time.Duration
}

func NewClient(mgr *worker.Manager) *Client {
	return &Client{mgr: mgr, kind: Kind, timeout: 5 * time.Second}
}

func (c *Client) WithTimeout(d time.Duration) *Client {
	c.timeout = d
	return c
}

func (c *Client) CountTotal(ctx context.Context, texts []string, provider, model string) (int, error) {
	if len(texts) == 0 {
		return 0, nil
	}
	if c == nil || c.mgr == nil {
		return 0, errors.New("tokenizer: no worker manager")
	}
	total := 0
	for start := 0; start < len(texts); start += MaxBatchSize {
		end := start + MaxBatchSize
		if end > len(texts) {
			end = len(texts)
		}
		n, err := c.countChunk(ctx, texts[start:end], provider, model)
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

func (c *Client) CountEach(ctx context.Context, texts []string, provider, model string) ([]int, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	if c == nil || c.mgr == nil {
		return nil, errors.New("tokenizer: no worker manager")
	}
	out := make([]int, 0, len(texts))
	for start := 0; start < len(texts); start += MaxBatchSize {
		end := min(start+MaxBatchSize, len(texts))
		counts, err := c.countChunkEach(ctx, texts[start:end], provider, model)
		if err != nil {
			return nil, err
		}
		out = append(out, counts...)
	}
	return out, nil
}

func (c *Client) CountConversation(ctx context.Context, model string, system, tools []string, messages []ChatMessage) (int, bool, error) {
	if c == nil || c.mgr == nil {
		return 0, false, errors.New("tokenizer: no worker manager")
	}
	conn, err := c.mgr.Pick(ctx, c.kind)
	if err != nil {
		return 0, false, fmt.Errorf("tokenizer: pick worker: %w", err)
	}
	if c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	req := &CountConversationRequest{Model: model, System: system, Tools: tools, Messages: messages}
	var resp CountConversationResponse
	if err := conn.GRPC().Invoke(ctx,
		"/"+ServiceName+"/"+MethodCountConversation,
		req, &resp,
		grpc.CallContentSubtype(CodecName),
	); err != nil {
		return 0, false, fmt.Errorf("tokenizer: rpc: %w", err)
	}
	return resp.Total, resp.OK, nil
}

func (c *Client) countChunkEach(ctx context.Context, texts []string, provider, model string) ([]int, error) {
	conn, err := c.mgr.Pick(ctx, c.kind)
	if err != nil {
		return nil, fmt.Errorf("tokenizer: pick worker: %w", err)
	}
	if c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	req := &CountRequest{Texts: texts, Provider: provider, Model: model}
	var resp CountResponse
	if err := conn.GRPC().Invoke(ctx,
		"/"+ServiceName+"/"+MethodCount,
		req, &resp,
		grpc.CallContentSubtype(CodecName),
	); err != nil {
		return nil, fmt.Errorf("tokenizer: rpc: %w", err)
	}
	if len(resp.Counts) != len(texts) {
		return nil, fmt.Errorf("tokenizer: per-text count mismatch (got %d, want %d)", len(resp.Counts), len(texts))
	}
	return resp.Counts, nil
}

func (c *Client) countChunk(ctx context.Context, texts []string, provider, model string) (int, error) {
	conn, err := c.mgr.Pick(ctx, c.kind)
	if err != nil {
		return 0, fmt.Errorf("tokenizer: pick worker: %w", err)
	}
	if c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	req := &CountRequest{Texts: texts, Provider: provider, Model: model}
	var resp CountResponse
	if err := conn.GRPC().Invoke(ctx,
		"/"+ServiceName+"/"+MethodCount,
		req, &resp,
		grpc.CallContentSubtype(CodecName),
	); err != nil {
		return 0, fmt.Errorf("tokenizer: rpc: %w", err)
	}
	return resp.Total, nil
}
