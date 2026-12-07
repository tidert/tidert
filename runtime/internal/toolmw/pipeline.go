package toolmw

import (
	"context"
	"log/slog"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

type CallContext struct {
	AppID     string
	SessionID string
	UserID    string
	AgentID   string
	ModuleID  string
	ToolName  string
	Params    []byte
	Attempt   int
}

type Next func(ctx context.Context, cc CallContext) (tool.Result, error)

type Middleware interface {
	Name() string
	Handle(ctx context.Context, cc CallContext, next Next) (tool.Result, error)
}

type Pipeline struct {
	chain  []Middleware
	logger *slog.Logger
}

func New(chain []Middleware, logger *slog.Logger) *Pipeline {
	if len(chain) == 0 {
		return nil
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Pipeline{chain: chain, logger: logger}
}

func (p *Pipeline) Names() []string {
	if p == nil {
		return nil
	}
	out := make([]string, len(p.chain))
	for i, mw := range p.chain {
		out[i] = mw.Name()
	}
	return out
}

func (p *Pipeline) Run(ctx context.Context, params []byte, terminal func(context.Context) (tool.Result, error)) (tool.Result, error) {
	if p == nil || len(p.chain) == 0 {
		return terminal(ctx)
	}
	id, _ := tool.IdentityFromContext(ctx)
	cc := CallContext{
		AppID: id.AppID, SessionID: id.SessionID, UserID: id.UserID, AgentID: id.AgentID,
		ModuleID: id.ModuleID, ToolName: id.ToolName, Params: params, Attempt: 1,
	}

	next := Next(func(ctx context.Context, _ CallContext) (tool.Result, error) {
		return terminal(ctx)
	})
	for i := len(p.chain) - 1; i >= 0; i-- {
		mw, inner := p.chain[i], next
		next = func(ctx context.Context, cc CallContext) (tool.Result, error) {
			return mw.Handle(ctx, cc, inner)
		}
	}
	return next(ctx, cc)
}
