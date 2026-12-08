package middlewareplugin

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"google.golang.org/grpc"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/ports"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/module/service"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/worker"
)

type Picker interface {
	Pick(ctx context.Context, kind worker.Kind) (worker.Conn, error)
}

type Proxy struct {
	name     string
	moduleID string
	kind     worker.Kind
	picker   Picker
	timeout  time.Duration
	failOpen bool
	logger   *slog.Logger
}

type Options struct {
	Name     string
	ModuleID string
	Kind     worker.Kind
	Picker   Picker
	Timeout  time.Duration
	FailOpen bool
	Logger   *slog.Logger
}

func New(opts Options) (*Proxy, error) {
	if opts.ModuleID == "" || opts.Kind == "" {
		return nil, fmt.Errorf("middlewareplugin: module and kind are required")
	}
	if opts.Picker == nil {
		return nil, fmt.Errorf("middlewareplugin: nil picker")
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = 5 * time.Second
	}
	name := opts.Name
	if name == "" {
		name = "custom:" + opts.ModuleID
	}
	return &Proxy{
		name: name, moduleID: opts.ModuleID, kind: opts.Kind,
		picker: opts.Picker, timeout: timeout, failOpen: opts.FailOpen, logger: logger,
	}, nil
}

func (p *Proxy) Name() string { return p.name }

func (p *Proxy) Before(ctx context.Context, mctx *ports.MiddlewareContext) (string, bool, error) {
	var res BeforeResult
	if err := p.call(ctx, ToolBefore, BeforeRequest{Context: contextFromPorts(mctx)}, &res); err != nil {
		if p.failOpen {
			p.logger.Warn("middleware_plugin_before_failed_open", slog.String("mw", p.name), slog.String("err", err.Error()))
			return "", false, nil
		}
		return "", false, err
	}
	if res.SystemPrompt != "" {
		mctx.SystemPrompt = res.SystemPrompt
	}
	if len(res.Messages) > 0 {
		mctx.Messages = messagesToPorts(res.Messages)
	}
	return res.Response, res.ShortCircuit, nil
}

func (p *Proxy) After(ctx context.Context, mctx *ports.MiddlewareContext, response string, toolCalls []ports.LLMToolCall) (string, error) {
	var res AfterResult
	req := AfterRequest{Context: contextFromPorts(mctx), Response: response, ToolCalls: toolCallsFromPorts(toolCalls)}
	if err := p.call(ctx, ToolAfter, req, &res); err != nil {
		if p.failOpen {
			p.logger.Warn("middleware_plugin_after_failed_open", slog.String("mw", p.name), slog.String("err", err.Error()))
			return response, nil
		}
		return response, err
	}
	return res.Response, nil
}

func (p *Proxy) call(ctx context.Context, toolName string, req any, out any) error {
	if p.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, p.timeout)
		defer cancel()
	}
	conn, err := p.picker.Pick(ctx, p.kind)
	if err != nil {
		return fmt.Errorf("pick worker %q: %w", p.kind, err)
	}
	params, err := json.Marshal(req)
	if err != nil {
		return err
	}
	ir := &service.InvokeRequest{ModuleID: p.moduleID, ToolName: toolName, Params: params}
	if dl, ok := ctx.Deadline(); ok {
		ir.DeadlineMs = time.Until(dl).Milliseconds()
	}
	ov := new(service.InvokeResponse)
	if err := conn.GRPC().Invoke(ctx,
		"/"+service.ServiceName+"/"+service.MethodInvoke,
		ir, ov, grpc.CallContentSubtype(service.CodecName),
	); err != nil {
		return fmt.Errorf("invoke %s.%s: %w", p.moduleID, toolName, err)
	}
	if !ov.Result.Success {
		return fmt.Errorf("plugin %s.%s: %s", p.moduleID, toolName, ov.Result.Error)
	}
	b, err := json.Marshal(ov.Result.Data)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

var _ ports.AppMiddleware = (*Proxy)(nil)
