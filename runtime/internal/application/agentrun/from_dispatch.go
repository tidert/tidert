package agentrun

import (
	"context"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

type ToolPipeline interface {
	Run(ctx context.Context, params []byte, terminal func(context.Context) (tool.Result, error)) (tool.Result, error)
}

type PipelineSource interface {
	PipelineFor(appID, moduleID string) ToolPipeline
}

type callStartKey struct{}

func WithCallStart(ctx context.Context, t time.Time) context.Context {
	return context.WithValue(ctx, callStartKey{}, t)
}

func CallStart(ctx context.Context) (time.Time, bool) {
	t, ok := ctx.Value(callStartKey{}).(time.Time)
	return t, ok
}
