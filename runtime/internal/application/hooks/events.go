package hooks

import "github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"

func canonicalEvent(e schema.HookEvent) schema.HookEvent {
	switch e {
	case schema.HookEventPreToolUse:
		return schema.HookEventToolStart
	case schema.HookEventPostToolUse:
		return schema.HookEventToolEnd
	case schema.HookEventUserPrompt:
		return schema.HookEventTurnStart
	case schema.HookEventPreFinish:
		return schema.HookEventStop
	}
	return e
}

func hookMatchesEvent(h schema.Hook, fired schema.HookEvent) bool {
	canonicalFired := canonicalEvent(fired)
	for _, raw := range []schema.HookEvent{h.On, h.Event, h.OnTrue} {
		if raw == "" {
			continue
		}
		if canonicalEvent(raw) == canonicalFired {
			return true
		}
	}
	return false
}
