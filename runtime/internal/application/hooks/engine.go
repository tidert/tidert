package hooks

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
)

type Sink interface {
	AppendDurable(ctx context.Context, ev sessionstore.Event) (uint64, error)
}

type ToolCaller interface {
	Call(ctx context.Context, name string, args map[string]any) (string, error)
}

type Engine struct {
	Hooks []schema.Hook

	Deps ActionDeps

	nowFn func() time.Time

	Async bool

	state sync.Map
}

type hookState struct {
	fires       atomic.Int64
	lastFiredNs atomic.Int64
}

func New(appHooks []schema.Hook, deps ActionDeps) *Engine {
	sorted := append([]schema.Hook(nil), appHooks...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return effectivePriority(sorted[i]) < effectivePriority(sorted[j])
	})
	return &Engine{
		Hooks: sorted,
		Deps:  deps,
		Async: true,
		nowFn: time.Now,
	}
}

type FireResult struct {
	Gate     *GateDecision
	Injects  []*MessageInjection
	Modified bool
}

func (e *Engine) Fire(
	ctx context.Context,
	fired schema.HookEvent,
	agentHooks []schema.Hook,
	payload Payload,
) FireResult {
	if e == nil {
		return FireResult{}
	}
	if ctx.Err() != nil {
		return FireResult{}
	}
	payload.Event = fired

	var merged []schema.Hook
	if len(agentHooks) == 0 {
		merged = e.Hooks
	} else {
		merged = mergeHookSets(e.Hooks, agentHooks)
		sort.SliceStable(merged, func(i, j int) bool {
			return effectivePriority(merged[i]) < effectivePriority(merged[j])
		})
	}
	if len(merged) == 0 {
		return FireResult{}
	}

	var (
		result FireResult
		wg     sync.WaitGroup
	)
	for _, hook := range merged {
		if !hookMatchesEvent(hook, fired) {
			continue
		}
		if !EvalCondition(hook.Condition, payload) {
			continue
		}
		if !e.allowFire(hook) {
			continue
		}
		sync := isSyncAction(hook.Action, fired)
		if sync {
			ef, err := safeRunAction(ctx, hook.Action, payload, e.Deps)
			if err != nil && e.Deps.Logger != nil {
				e.Deps.Logger.Warn("hook: action failed",
					"hook_id", hook.ID,
					"action", string(hook.Action.Type),
					"err", err.Error())
			}
			blocked := ef.Gate != nil && !ef.Gate.Allow
			e.emitFired(ctx, hook, payload, blocked, err)
			result = applyEffects(result, ef)
			if blocked {
				return result
			}
			continue
		}
		if e.Async {
			wg.Add(1)
			h := hook
			pl := payload.cloneForAsync()
			// context.WithoutCancel: the caller (session_runner.runOnce) cancels
			// ctx the instant the turn's synchronous work returns - it doesn't
			// wait for these fire-and-forget goroutines. Without detaching, any
			// async action slower than that (a real web.search call, a shell
			// command) gets its context canceled mid-flight almost every time,
			// silently. Detached actions get their own bounded lifetime instead
			// via hook.Timeout (falls back to defaultAsyncHookTimeout).
			detached := context.WithoutCancel(ctx)
			go func() {
				defer safego.Recover("hooks.asyncAction")
				defer wg.Done()
				actionCtx, cancel := context.WithTimeout(detached, asyncHookTimeout(h))
				defer cancel()
				e.runHookAsync(actionCtx, h, pl)
			}()
		} else {
			e.runHookAsync(ctx, hook, payload)
		}
	}
	if !e.Async {
		wg.Wait()
	}
	return result
}

func (e *Engine) emitFired(ctx context.Context, hook schema.Hook, p Payload, blocked bool, actionErr error) {
	if e == nil || e.Deps.Sink == nil || p.SessionID == "" {
		return
	}
	payload := &sessionstore.HookPayload{
		HookID:  hook.ID,
		Event:   string(p.Event),
		Action:  string(hook.Action.Type),
		AgentID: p.AgentID,
		Blocked: blocked,
	}
	if actionErr != nil {
		payload.Error = actionErr.Error()
	}
	_, _ = e.Deps.Sink.AppendDurable(ctx, sessionstore.Event{
		Type:       sessionstore.EventHookFired,
		SessionID:  p.SessionID,
		AppID:      p.AppID,
		UserID:     p.UserID,
		TsUnixNano: time.Now().UnixNano(),
		Hook:       payload,
	})
}

func safeRunAction(ctx context.Context, action schema.HookAction, payload Payload, deps ActionDeps) (ef ActionEffects, err error) {
	defer func() {
		if r := recover(); r != nil {
			ef = ActionEffects{}
			err = fmt.Errorf("hook action %q panicked: %v", action.Type, r)
		}
	}()
	return RunAction(ctx, action, payload, deps)
}

func (e *Engine) runHookAsync(ctx context.Context, hook schema.Hook, payload Payload) {
	defer func() {
		if r := recover(); r != nil && e.Deps.Logger != nil {
			e.Deps.Logger.Error("hook: panic",
				"hook_id", hook.ID, "panic", r)
		}
	}()
	_, err := RunAction(ctx, hook.Action, payload, e.Deps)
	if err != nil && e.Deps.Logger != nil {
		e.Deps.Logger.Warn("hook: async action failed",
			"hook_id", hook.ID,
			"action", string(hook.Action.Type),
			"err", err.Error())
	}
	e.emitFired(ctx, hook, payload, false, err)
}

func (e *Engine) allowFire(hook schema.Hook) bool {
	if hook.Enabled != nil && !*hook.Enabled {
		return false
	}
	st := e.stateFor(hook.ID)
	now := e.now().UnixNano()

	if hook.Cooldown > 0 {
		for {
			last := st.lastFiredNs.Load()
			if last != 0 && float64(now-last)/1e9 < hook.Cooldown {
				return false
			}
			if st.lastFiredNs.CompareAndSwap(last, now) {
				break
			}
		}
	} else {
		st.lastFiredNs.Store(now)
	}

	if hook.MaxFires > 0 {
		for {
			f := st.fires.Load()
			if f >= int64(hook.MaxFires) {
				return false
			}
			if st.fires.CompareAndSwap(f, f+1) {
				return true
			}
		}
	}
	st.fires.Add(1)
	return true
}

func (e *Engine) stateFor(id string) *hookState {
	if v, ok := e.state.Load(id); ok {
		return v.(*hookState)
	}
	actual, _ := e.state.LoadOrStore(id, &hookState{})
	return actual.(*hookState)
}

func (e *Engine) FireCount(hookID string) int {
	if v, ok := e.state.Load(hookID); ok {
		return int(v.(*hookState).fires.Load())
	}
	return 0
}

func effectivePriority(h schema.Hook) int {
	if h.Priority == 0 {
		return 100
	}
	return h.Priority
}

func mergeHookSets(app, agent []schema.Hook) []schema.Hook {
	out := make([]schema.Hook, 0, len(app)+len(agent))
	out = append(out, app...)
	out = append(out, agent...)
	return out
}

const defaultAsyncHookTimeout = 30 * time.Second

// asyncHookTimeout bounds a detached async action's lifetime so it can't run
// forever once decoupled from the turn's own cancellation. hook.Timeout
// (seconds) opts a hook into a longer or shorter budget; unset falls back to
// defaultAsyncHookTimeout.
func asyncHookTimeout(h schema.Hook) time.Duration {
	if h.Timeout > 0 {
		return time.Duration(h.Timeout * float64(time.Second))
	}
	return defaultAsyncHookTimeout
}

func isSyncAction(a schema.HookAction, event schema.HookEvent) bool {
	canonical := canonicalEvent(event)
	switch a.Type {
	case "gate":
		return canonical == schema.HookEventToolStart ||
			canonical == schema.HookEventStop ||
			canonical == schema.HookEventApprovalRequest
	case "transform_params":
		return canonical == schema.HookEventToolStart
	case "transform_result":
		return canonical == schema.HookEventToolEnd
	case "inject_message", "compact_context", "module_action_inject":
		return true
	case "lsp_diagnose":
		return canonical == schema.HookEventToolEnd
	case "chain":
		for _, sub := range chainSubActions(a.Params) {
			if isSyncAction(sub, event) {
				return true
			}
		}
	}
	return false
}

func chainSubActions(params map[string]any) []schema.HookAction {
	raw, ok := params["actions"].([]any)
	if !ok {
		return nil
	}
	out := make([]schema.HookAction, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		t, _ := m["type"].(string)
		p := make(map[string]any, len(m))
		for k, v := range m {
			if k != "type" {
				p[k] = v
			}
		}
		out = append(out, schema.HookAction{Type: schema.HookActionType(t), Params: p})
	}
	return out
}

func applyEffects(r FireResult, ef ActionEffects) FireResult {
	if ef.Gate != nil {
		r.Gate = ef.Gate
	}
	r.Injects = append(r.Injects, ef.Injects...)
	if ef.Modified {
		r.Modified = true
	}
	return r
}

func (e *Engine) now() time.Time {
	if e.nowFn != nil {
		return e.nowFn()
	}
	return time.Now()
}
