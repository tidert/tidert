package middleware

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/ports"
)

type Sink interface {
	AppendDurable(ctx context.Context, ev sessionstore.Event) (uint64, error)
}

type Pipeline struct {
	chain  []ports.AppMiddleware
	logger *slog.Logger
	sink   Sink
	appID  string
}

func (p *Pipeline) WithSink(sink Sink, appID string) *Pipeline {
	if p == nil {
		return nil
	}
	p.sink = sink
	p.appID = appID
	return p
}

func (p *Pipeline) emitRan(ctx context.Context, mctx *ports.MiddlewareContext, name, phase string, blocked bool, err error) {
	if p == nil || p.sink == nil || mctx == nil || mctx.SessionID == "" {
		return
	}
	payload := &sessionstore.MiddlewarePayload{
		Name:    name,
		Phase:   phase,
		AgentID: mctx.AgentID,
		Blocked: blocked,
	}
	if err != nil {
		payload.Error = err.Error()
	}
	_, _ = p.sink.AppendDurable(ctx, sessionstore.Event{
		Type:       sessionstore.EventMiddlewareRan,
		SessionID:  mctx.SessionID,
		AppID:      p.appID,
		UserID:     mctx.UserID,
		TsUnixNano: time.Now().UnixNano(),
		Middleware: payload,
	})
}

func New(chain []ports.AppMiddleware, logger *slog.Logger) *Pipeline {
	if logger == nil {
		logger = slog.Default()
	}
	return &Pipeline{chain: chain, logger: logger}
}

func (p *Pipeline) Before(ctx context.Context, mctx *ports.MiddlewareContext) (response string, shortCircuit bool, err error) {
	for _, mw := range p.chain {
		out, sc, err := mw.Before(ctx, mctx)
		p.emitRan(ctx, mctx, mw.Name(), "before", sc, err)
		if err != nil {
			return "", false, fmt.Errorf("middleware %s.Before: %w", mw.Name(), err)
		}
		if sc {
			p.logger.Info("middleware short-circuit", slog.String("middleware", mw.Name()))
			return out, true, nil
		}
	}
	return "", false, nil
}

func (p *Pipeline) After(ctx context.Context, mctx *ports.MiddlewareContext, response string, toolCalls []ports.LLMToolCall) (string, error) {
	current := response
	for i := len(p.chain) - 1; i >= 0; i-- {
		mw := p.chain[i]
		out, err := mw.After(ctx, mctx, current, toolCalls)
		if err != nil {
			return current, fmt.Errorf("middleware %s.After: %w", mw.Name(), err)
		}
		current = out
	}
	return current, nil
}

func (p *Pipeline) Names() []string {
	names := make([]string, len(p.chain))
	for i, mw := range p.chain {
		names[i] = mw.Name()
	}
	return names
}
