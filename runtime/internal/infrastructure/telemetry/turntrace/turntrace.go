package turntrace

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

const (
	maxText      = 500
	staleAfter   = 30 * time.Minute
	maxOpenTurns = 50_000
	queueSize    = 8192
)

type Subscriber interface {
	SubscribeAll(cb func(sessionstore.Event)) (*sessionstore.Subscription, error)
}

func Enabled() bool {
	return strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")) != "" ||
		strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")) != ""
}

func Start(ctx context.Context, sessions Subscriber, logger *slog.Logger) (func(context.Context) error, error) {
	if !Enabled() {
		return func(context.Context) error { return nil }, nil
	}
	exporter, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, err
	}
	service := strings.TrimSpace(os.Getenv("OTEL_SERVICE_NAME"))
	if service == "" {
		service = "fluxrt"
	}
	provider := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter, sdktrace.WithMaxQueueSize(queueSize)),
		sdktrace.WithResource(resource.NewSchemaless(semconv.ServiceName(service))),
	)
	rec := NewRecorder(provider.Tracer("fluxrt/turns"))
	sub, err := sessions.SubscribeAll(rec.Observe)
	if err != nil {
		_ = provider.Shutdown(ctx)
		return nil, err
	}
	if logger != nil {
		logger.Info("turntrace: agent turns are exported as OpenTelemetry traces", slog.String("service", service))
	}
	return func(ctx context.Context) error {
		sub.Cancel()
		return provider.Shutdown(ctx)
	}, nil
}

type openTurn struct {
	ctx      context.Context
	span     trace.Span
	tools    map[string]trace.Span
	lastSeen time.Time
}

type Recorder struct {
	tracer trace.Tracer
	turns  map[string]*openTurn
	now    func() time.Time
}

func NewRecorder(tracer trace.Tracer) *Recorder {
	return &Recorder{tracer: tracer, turns: map[string]*openTurn{}, now: time.Now}
}

func (r *Recorder) Observe(ev sessionstore.Event) {
	at := time.Unix(0, ev.TsUnixNano)
	if ev.TsUnixNano == 0 {
		at = r.now()
	}
	switch ev.Type {
	case sessionstore.EventTurnStarted:
		r.startTurn(ev, at)
		return
	case sessionstore.EventTurnEnded:
		r.endTurn(ev, at)
		return
	}
	t := r.turns[ev.SessionID]
	if t == nil {
		return
	}
	t.lastSeen = at
	switch ev.Type {
	case sessionstore.EventToolCall:
		r.startTool(t, ev, at)
	case sessionstore.EventToolResult:
		r.endTool(t, ev, at)
	case sessionstore.EventTokenUsage, sessionstore.EventCostUpdate:
		if c := ev.Cost; c != nil {
			t.span.SetAttributes(
				attribute.Int64("fluxrt.tokens.in", c.TokensIn),
				attribute.Int64("fluxrt.tokens.out", c.TokensOut),
				attribute.Int64("fluxrt.tokens.cache_read", c.CacheReadTokens),
				attribute.Float64("fluxrt.cost.usd", c.UsdTotal),
			)
		}
	case sessionstore.EventContextTokens:
		if c := ev.CtxTokens; c != nil {
			t.span.SetAttributes(
				attribute.Int("fluxrt.context.tokens", c.Total),
				attribute.Int("fluxrt.context.limit", c.Limit),
				attribute.Float64("fluxrt.context.pressure", c.Pressure),
			)
		}
	case sessionstore.EventContextCompacted:
		if c := ev.CtxCompact; c != nil {
			t.span.AddEvent("context compacted", trace.WithTimestamp(at), trace.WithAttributes(
				attribute.Int("fluxrt.compact.tokens_before", c.TokensBefore),
				attribute.Int("fluxrt.compact.tokens_freed", c.TokensFreed),
				attribute.Int("fluxrt.compact.messages_dropped", c.MessagesDropped),
				attribute.String("fluxrt.compact.strategy", c.Strategy),
			))
		}
	case sessionstore.EventTurnRetry:
		if p := ev.Retry; p != nil {
			t.span.AddEvent("model call retried", trace.WithTimestamp(at), trace.WithAttributes(
				attribute.Int("fluxrt.retry.attempt", p.Attempt),
				attribute.String("fluxrt.retry.code", p.Code),
				attribute.String("fluxrt.retry.message", clip(p.Message)),
			))
		}
	case sessionstore.EventError:
		if p := ev.Error; p != nil {
			message := firstNonEmpty(p.Message, p.Error)
			t.span.AddEvent("exception", trace.WithTimestamp(at), trace.WithAttributes(
				attribute.String("exception.type", firstNonEmpty(p.Code, p.Category, "error")),
				attribute.String("exception.message", clip(message)),
				attribute.String("fluxrt.error.source", p.Source),
			))
			if p.Fatal {
				t.span.SetStatus(codes.Error, clip(message))
			}
		}
	}
}

func (r *Recorder) startTurn(ev sessionstore.Event, at time.Time) {
	r.sweep(at)
	if old := r.turns[ev.SessionID]; old != nil {
		r.close(old, at, codes.Error, "a new turn started before this one ended")
	}
	attrs := []attribute.KeyValue{
		attribute.String("fluxrt.session_id", ev.SessionID),
		attribute.String("fluxrt.app_id", ev.AppID),
		attribute.String("fluxrt.user_id", ev.UserID),
	}
	if ev.Turn != nil {
		attrs = append(attrs, attribute.String("fluxrt.turn_id", ev.Turn.TurnID), attribute.String("fluxrt.agent_id", ev.Turn.AgentID))
	}
	ctx, span := r.tracer.Start(context.Background(), "agent turn", trace.WithTimestamp(at), trace.WithAttributes(attrs...))
	r.turns[ev.SessionID] = &openTurn{ctx: ctx, span: span, tools: map[string]trace.Span{}, lastSeen: at}
}

func (r *Recorder) endTurn(ev sessionstore.Event, at time.Time) {
	t := r.turns[ev.SessionID]
	if t == nil {
		return
	}
	code, message := codes.Ok, ""
	if p := ev.Turn; p != nil {
		t.span.SetAttributes(attribute.String("fluxrt.turn.status", p.Status), attribute.String("fluxrt.turn.phase", p.Phase))
		if p.Code != "" {
			t.span.SetAttributes(attribute.String("fluxrt.turn.code", p.Code))
		}
		switch p.Status {
		case "errored":
			code, message = codes.Error, clip(firstNonEmpty(p.Reason, p.Detail, p.Code, "the turn failed"))
		case "interrupted":
			t.span.SetAttributes(attribute.String("fluxrt.turn.interrupted_by", clip(p.Reason)))
		}
	}
	r.close(t, at, code, message)
	delete(r.turns, ev.SessionID)
}

func (r *Recorder) startTool(t *openTurn, ev sessionstore.Event, at time.Time) {
	if ev.Tool == nil || ev.Tool.CallID == "" {
		return
	}
	_, span := r.tracer.Start(t.ctx, "tool "+ev.Tool.Name, trace.WithTimestamp(at), trace.WithAttributes(
		attribute.String("fluxrt.tool.name", ev.Tool.Name),
		attribute.String("fluxrt.tool.call_id", ev.Tool.CallID),
	))
	t.tools[ev.Tool.CallID] = span
}

func (r *Recorder) endTool(t *openTurn, ev sessionstore.Event, at time.Time) {
	if ev.Tool == nil {
		return
	}
	span := t.tools[ev.Tool.CallID]
	if span == nil {
		return
	}
	delete(t.tools, ev.Tool.CallID)
	if ev.Tool.DurationMs > 0 {
		span.SetAttributes(attribute.Int64("fluxrt.tool.duration_ms", ev.Tool.DurationMs))
	}
	if ev.Tool.Error != "" || ev.Tool.Status == "error" {
		message := clip(firstNonEmpty(ev.Tool.Error, ev.Tool.Detail, "the tool failed"))
		span.SetAttributes(attribute.String("fluxrt.tool.error", message))
		span.SetStatus(codes.Error, message)
		t.span.SetAttributes(attribute.Bool("fluxrt.turn.tool_failed", true))
	}
	span.End(trace.WithTimestamp(at))
}

func (r *Recorder) close(t *openTurn, at time.Time, code codes.Code, message string) {
	for id, span := range t.tools {
		span.SetStatus(codes.Error, "no result before the turn ended")
		span.End(trace.WithTimestamp(at))
		delete(t.tools, id)
	}
	if code == codes.Error {
		t.span.SetStatus(codes.Error, message)
	}
	t.span.End(trace.WithTimestamp(at))
}

func (r *Recorder) sweep(at time.Time) {
	for sid, t := range r.turns {
		if at.Sub(t.lastSeen) > staleAfter || len(r.turns) > maxOpenTurns {
			r.close(t, at, codes.Error, "no end of turn was seen")
			delete(r.turns, sid)
		}
	}
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxText {
		return s
	}
	return s[:maxText] + "…"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
