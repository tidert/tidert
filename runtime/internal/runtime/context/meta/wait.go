package meta

import (
	"context"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime"
)

// EventWaiter lets the wait tool block until a meaningful event lands on the
// session (a sub-agent finished, a background task ended, the user sent a
// message mid-turn), or a timeout. Injected by the daemon, which owns the event
// bus - this package stays decoupled from it. cancel unsubscribes; it is always
// safe to call.
type EventWaiter interface {
	Subscribe(sessionID string, cb func(sessionstore.Event)) (cancel func(), err error)
}

const (
	waitDefaultSeconds = 30
	waitMaxSeconds     = 600
)

// handleWait blocks up to `timeout_seconds`, but returns EARLY the moment a
// meaningful event arrives on the session - so an agent that fired off a
// sub-agent or a background task can wait for it without polling in a loop. It
// wakes on a sub-agent finishing or erroring, a background task reaching a
// terminal state, or the user sending a message mid-turn; it ignores noise
// (progress ticks, its own tool events, keepalives).
func (m *MetaDispatcher) handleWait(ctx context.Context, call runtime.ToolInvocation) runtime.ToolOutcome {
	timeout := waitDefaultSeconds
	if v, ok := numArg(call.Args, "timeout_seconds", "seconds", "timeout"); ok && v > 0 {
		timeout = v
	}
	if timeout > waitMaxSeconds {
		timeout = waitMaxSeconds
	}
	reason := strings.TrimSpace(firstString(call.Args, "reason"))

	// No waiter wired (or no session): degrade to a plain sleep so the tool
	// still does something sane rather than erroring.
	if m.SessionEvents == nil || m.SessionID(call) == "" {
		select {
		case <-time.After(time.Duration(timeout) * time.Second):
		case <-ctx.Done():
			return errored("wait cancelled: " + ctx.Err().Error())
		}
		return jsonOutcome(map[string]any{"woke": "timeout", "waited_seconds": timeout, "reason": reason})
	}

	sid := m.SessionID(call)
	woke := make(chan sessionstore.Event, 8)
	cancel, err := m.SessionEvents.Subscribe(sid, func(ev sessionstore.Event) {
		if wakesWait(ev) {
			select {
			case woke <- ev:
			default: // buffer full: an earlier wake is already queued, fine
			}
		}
	})
	if err != nil {
		// Can't subscribe: fall back to a plain sleep.
		select {
		case <-time.After(time.Duration(timeout) * time.Second):
		case <-ctx.Done():
			return errored("wait cancelled: " + ctx.Err().Error())
		}
		return jsonOutcome(map[string]any{"woke": "timeout", "waited_seconds": timeout, "reason": reason})
	}
	defer cancel()

	timer := time.NewTimer(time.Duration(timeout) * time.Second)
	defer timer.Stop()

	select {
	case ev := <-woke:
		out := map[string]any{"woke": "event", "event": string(ev.Type)}
		if reason != "" {
			out["reason"] = reason
		}
		switch ev.Type {
		case sessionstore.EventAgentResult:
			if ev.Agent != nil {
				out["run_id"] = ev.Agent.RunID
				out["agent_id"] = ev.Agent.Kind
				out["status"] = ev.Agent.Status
			}
			out["note"] = "A sub-agent finished. Check its result and continue."
		case sessionstore.EventBackgroundTask:
			if ev.Background != nil {
				out["task_id"] = ev.Background.TaskID
				out["state"] = ev.Background.State
			}
			out["note"] = "A background task reached a terminal state. Check it and continue."
		case sessionstore.EventUserMessage:
			out["note"] = "The user sent a message while you were waiting."
		}
		return jsonOutcome(out)
	case <-timer.C:
		out := map[string]any{"woke": "timeout", "waited_seconds": timeout}
		if reason != "" {
			out["reason"] = reason
		}
		out["note"] = "Nothing happened within the wait window. Re-check state and decide whether to wait again."
		return jsonOutcome(out)
	case <-ctx.Done():
		return errored("wait cancelled: " + ctx.Err().Error())
	}
}

// wakesWait reports whether an event is a meaningful state change the wait tool
// should return early on - a sub-agent terminal result, a background task
// reaching a terminal state, or a mid-turn user message. Progress ticks, tool
// call/result events and keepalives are deliberately ignored.
func wakesWait(ev sessionstore.Event) bool {
	switch ev.Type {
	case sessionstore.EventAgentResult:
		// agent_result is emitted once, at the sub-agent's end - always terminal.
		return true
	case sessionstore.EventBackgroundTask:
		if ev.Background == nil {
			return false
		}
		switch ev.Background.State {
		case "completed", "errored", "cancelled":
			return true
		}
		return false // "running" and other intermediate ticks
	case sessionstore.EventUserMessage:
		return true
	default:
		return false
	}
}

// numArg reads the first present numeric argument (accepts float64/int/json
// number/string) among keys.
func numArg(args map[string]any, keys ...string) (int, bool) {
	for _, k := range keys {
		v, ok := args[k]
		if !ok {
			continue
		}
		switch n := v.(type) {
		case float64:
			return int(n), true
		case int:
			return n, true
		case int64:
			return int(n), true
		case string:
			s := strings.TrimSpace(n)
			if s == "" {
				continue
			}
			var out int
			neg := false
			for i, c := range s {
				if i == 0 && c == '-' {
					neg = true
					continue
				}
				if c < '0' || c > '9' {
					return 0, false
				}
				out = out*10 + int(c-'0')
			}
			if neg {
				out = -out
			}
			return out, true
		}
	}
	return 0, false
}
