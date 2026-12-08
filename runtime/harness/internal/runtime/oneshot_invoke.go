package runtime

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

const defaultMaxCallAppDepth = 4

type oneShotDepthKey struct{}

func callAppDepthFromCtx(ctx context.Context) int {
	if v, ok := ctx.Value(oneShotDepthKey{}).(int); ok {
		return v
	}
	return 0
}

func withCallAppDepth(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, oneShotDepthKey{}, n)
}

func (e *Engine) maxCallAppDepth() int {
	if e.MaxCallAppDepth > 0 {
		return e.MaxCallAppDepth
	}
	return defaultMaxCallAppDepth
}

func (e *Engine) InvokeOneShot(ctx context.Context, req OneShotInvokeRequest) (*OneShotInvokeResult, error) {
	depth := callAppDepthFromCtx(ctx)
	if depth >= e.maxCallAppDepth() {
		return nil, fmt.Errorf("%w: %d hops (%s -> %s)", ErrOneShotDepthExceeded, e.maxCallAppDepth(), req.CallerAppID, req.TargetAppID)
	}

	app, err := e.Apps.Get(ctx, req.TargetAppID)
	if err != nil {
		return nil, fmt.Errorf("%w: %q: %v", ErrOneShotAppNotFound, req.TargetAppID, err)
	}
	if app == nil || app.Meta == nil || !appmgr.RunnableByCaller(app.Meta, req.UserID) {
		return nil, fmt.Errorf("%w: %q", ErrOneShotAppNotFound, req.TargetAppID)
	}
	if app.Definition == nil || app.Definition.Runtime == nil || app.Definition.Runtime.Mode != schema.ModeOneShot {
		mode := ""
		if app.Definition != nil && app.Definition.Runtime != nil {
			mode = string(app.Definition.Runtime.Mode)
		}
		return nil, fmt.Errorf("%w: %q (mode=%q)", ErrOneShotNotOneShotMode, req.TargetAppID, mode)
	}

	if err := validateOneShotInput(app.Definition.Runtime.Input, req.Input); err != nil {
		return nil, fmt.Errorf("%w: for %q", err, req.TargetAppID)
	}

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = DefaultOneShotTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ctx = withCallAppDepth(ctx, depth+1)

	res, err := e.RunSubAgent(ctx, SubAgentSpec{
		AppID:   req.TargetAppID,
		UserID:  req.UserID,
		UserJWT: req.UserJWT,
		Task:    req.Input,
	})
	if err != nil {
		return nil, err
	}
	if res.Status != "completed" {
		return nil, fmt.Errorf("target app %q run %s: %s", req.TargetAppID, res.Status, res.Error)
	}

	out := &OneShotInvokeResult{Content: res.Content}
	if output := app.Definition.Runtime.Output; output != nil && output.Type == schema.OutputJSON {
		parsed, verr := validateOneShotOutput(output, res.Content)
		if verr != nil {
			if e.Logger != nil {
				e.Logger.Warn("runtime: one_shot output failed its runtime.output contract",
					slog.String("app", req.TargetAppID), slog.String("err", verr.Error()))
			}
			return nil, fmt.Errorf("%w: for %q: %v", ErrOneShotOutputSchemaMismatch, req.TargetAppID, verr)
		}
		out.JSON = parsed
	}
	return out, nil
}
