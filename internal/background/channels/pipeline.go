package channels

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

type Event struct {
	EventID   string
	Provider  string
	Adapter   string
	Source    string
	Message   string
	Payload   map[string]any
	Metadata  map[string]any
	Timestamp string
}

type Activation struct {
	Filtered     bool
	FilterReason string
	Agent        string
	Session      string
	ExactSession bool

	SessionStrategy string
	Owner           string
	Message         string
	Context         string
	Model           string
	Reply           string
	ExposeData      bool

	TriggerEvent map[string]any

	Deliver *Destination
}

type Destination struct {
	Adapter string
	Ref     map[string]any
}

type PrepareInvoker interface {
	Invoke(ctx context.Context, action string, params map[string]any) (any, error)
}

func Process(ctx context.Context, ev Event, ac ActivationConfig, mod ModuleConfig, inv PrepareInvoker) (Activation, error) {
	scope := buildScope(ev)

	if reason, ok := evalFilter(ac.Filter, scope); !ok {
		return Activation{Filtered: true, FilterReason: reason}, nil
	}

	for _, step := range ac.Prepare {
		if inv == nil {
			return Activation{}, fmt.Errorf("prepare step %q requires an invoker", step.Action)
		}
		res, err := inv.Invoke(ctx, step.Action, renderParams(step.Params, scope))
		if err != nil {
			return Activation{}, fmt.Errorf("prepare %q: %w", step.Action, err)
		}
		key := step.As
		if key == "" {
			key = afterDot(step.Action)
		}
		scope[key] = res
	}

	agent := ac.Agent
	if ac.Route != nil {
		agent = resolveRoute(ac.Route, scope)
	}
	if agent == "" {
		agent = mod.DefaultAgent
	}

	session, strat := resolveSession(ac.Session, ev, scope)
	owner := resolveOwner(ac.Owner, ev, scope)

	return Activation{
		Agent:           agent,
		Session:         session,
		ExactSession:    ac.ExactSession,
		SessionStrategy: strat,
		Owner:           owner,
		Message:         buildMessage(ac, ev, scope),
		Context:         Render(ac.Context, scope),
		Model:           strings.TrimSpace(Render(ac.Model, scope)),
		Reply:           replyOr(ac.Reply),
		ExposeData:      ac.ExposeData,
		TriggerEvent:    triggerScope(scope),
		Deliver:         resolveDeliver(ac.Deliver, scope),
	}, nil
}

func resolveDeliver(dc *DeliverConfig, scope map[string]any) *Destination {
	if dc == nil {
		return nil
	}
	adapter := strings.TrimSpace(Render(dc.Adapter, scope))
	if adapter == "" {
		return nil
	}
	ref := make(map[string]any, len(dc.Ref))
	for k, v := range dc.Ref {
		ref[k] = Render(v, scope)
	}
	return &Destination{Adapter: adapter, Ref: ref}
}

func resolveOwner(owner string, _ Event, scope map[string]any) string {
	s := strings.TrimSpace(owner)
	if s == "" {
		return ""
	}
	return sanitizeOwner(Render(s, scope))
}

func sanitizeOwner(s string) string {
	var b strings.Builder
	for _, r := range s {
		if isAlnum(r) || r == '-' || r == '_' || r == '.' || r == ':' || r == '@' {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}
	out := b.String()
	if len(out) > 128 {
		out = out[:128]
	}
	return out
}

func buildScope(ev Event) map[string]any {
	payload := ev.Payload
	if payload == nil {
		payload = map[string]any{}
	}
	meta := ev.Metadata
	if meta == nil {
		meta = map[string]any{}
	}
	return map[string]any{
		"event": map[string]any{
			"event_id":  ev.EventID,
			"provider":  ev.Provider,
			"adapter":   ev.Adapter,
			"source":    ev.Source,
			"message":   ev.Message,
			"timestamp": ev.Timestamp,
			"payload":   payload,
			"data":      payload,
			"metadata":  meta,
		},
	}
}

func triggerScope(scope map[string]any) map[string]any {
	if scope == nil {
		return nil
	}
	ev, ok := scope["event"].(map[string]any)
	if !ok || len(ev) == 0 {
		return nil
	}
	out := make(map[string]any, len(ev))
	for k, v := range ev {
		out[k] = v
	}
	return out
}

func evalFilter(conds []FilterCondition, scope map[string]any) (string, bool) {
	for _, c := range conds {
		v, _ := resolveDotpath(scope, c.Field)
		if !condPasses(c, v) {
			return c.Field, false
		}
	}
	return "", true
}

func condPasses(c FilterCondition, v any) bool {
	if c.Equals != nil && stringify(v) != stringify(c.Equals) {
		return false
	}
	if c.NotEquals != nil && stringify(v) == stringify(c.NotEquals) {
		return false
	}
	if c.Contains != nil && !strings.Contains(stringify(v), *c.Contains) {
		return false
	}
	if c.Gt != nil {
		f, ok := toFloat(v)
		if !ok || f <= *c.Gt {
			return false
		}
	}
	if c.Lt != nil {
		f, ok := toFloat(v)
		if !ok || f >= *c.Lt {
			return false
		}
	}
	return true
}

func resolveRoute(r *RouteConfig, scope map[string]any) string {
	v, _ := resolveDotpath(scope, r.Field)
	val := stringify(v)
	def := ""
	for _, rule := range r.Rules {
		if rule.Match != nil && *rule.Match == val {
			return rule.Agent
		}
		if rule.Default {
			def = rule.Agent
		}
	}
	return def
}

func resolveSession(strategy string, ev Event, scope map[string]any) (string, string) {
	s := strings.TrimSpace(strategy)
	switch {
	case s == "" || s == SessionPerEvent:
		return "", SessionPerEvent
	case s == SessionShared:
		return fmt.Sprintf("ch-%s-%s", ev.Provider, ev.Source), SessionShared
	default:
		return sanitizeSessionID(Render(s, scope)), "template"
	}
}

func sanitizeSessionID(s string) string {
	var b strings.Builder
	for _, r := range s {
		if isAlnum(r) || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}
	out := b.String()
	if len(out) > 128 {
		out = out[:128]
	}
	if out == "" {
		return "ch-evt-" + uuid.NewString()[:12]
	}
	return out
}

func buildMessage(ac ActivationConfig, ev Event, scope map[string]any) string {
	if ac.Message != "" {
		return Render(ac.Message, scope)
	}
	if ev.Message != "" {
		return ev.Message
	}
	if len(ev.Payload) > 0 {
		if b, err := json.Marshal(ev.Payload); err == nil {
			return string(b)
		}
	}
	return fmt.Sprintf("Event from %s", ev.Provider)
}

func renderParams(params map[string]any, scope map[string]any) map[string]any {
	out := make(map[string]any, len(params))
	for k, v := range params {
		out[k] = renderValue(v, scope)
	}
	return out
}

func renderValue(v any, scope map[string]any) any {
	switch x := v.(type) {
	case string:
		return Render(x, scope)
	case map[string]any:
		return renderParams(x, scope)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = renderValue(e, scope)
		}
		return out
	default:
		return v
	}
}

func replyOr(r string) string {
	if r == "" {
		return ReplyNone
	}
	return r
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func isAlnum(r rune) bool {
	return (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func afterDot(s string) string {
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return s[i+1:]
	}
	return s
}
