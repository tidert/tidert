package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

const defaultMaxCallAppDepth = 4
const DefaultOneShotTimeout = 15 * time.Minute

var (
	ErrOneShotAppNotFound          = errors.New("one_shot: target app not found")
	ErrOneShotNotOneShotMode       = errors.New("one_shot: target app is not runtime.mode: one_shot")
	ErrOneShotInputRequired        = errors.New("one_shot: input is required")
	ErrOneShotInputInvalid         = errors.New("one_shot: input does not match runtime.input contract")
	ErrOneShotInputUnsupported     = errors.New("one_shot: runtime.input.type is not carryable over this string-only transport")
	ErrOneShotOutputSchemaMismatch = errors.New("one_shot: output does not match runtime.output.schema_def")
	ErrOneShotDepthExceeded        = errors.New("one_shot: max chain depth exceeded")
)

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

type OneShotInvokeRequest struct {
	CallerAppID string
	TargetAppID string
	UserID      string
	UserJWT     string
	Input       string
	Timeout     time.Duration
}

type OneShotInvokeResult struct {
	Content string
	JSON    any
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
