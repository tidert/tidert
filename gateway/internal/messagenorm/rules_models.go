package messagenorm

import "strings"

// Per-model rules fire when the request's `model` alias matches a
// specific pattern, regardless of which provider serves it. Used for
// model families that depart from their provider's baseline contract:
//
//   - o1, o3, o4 (OpenAI reasoning): different param shape — already
//     handled by ProviderID promotion to ProviderOpenAIO1; we use
//     model rules only for cross-cutting concerns.
//   - deepseek-reasoner (R1): NO tool calling at all. Strip tools
//     from the request body regardless of provider (in case routed
//     via OpenRouter / DeepInfra).
//   - claude-*-thinking: requires the anthropic-beta header for
//     extended thinking; the gateway adds it here so the daemon
//     doesn't need provider awareness.
//   - gemini-*-thinking: returns thinking blocks; no request-side
//     change needed.

func init() {
	registry.setModelRules([]ModelRule{
		{Matcher: matchDeepSeekR1, Rule: ruleDeepSeekR1StripTools},
		{Matcher: matchClaudeThinking, Rule: ruleClaudeAddThinkingHeader},
		// DeepSeek V4+ thinking variants ("deepseek-v4-pro",
		// "deepseek-*-thinking"). Unlike R1 which auto-thinks, V4 needs
		// reasoning_effort to enable extended thinking. Auto-injects
		// "high" so the daemon doesn't need provider awareness.
		{Matcher: matchDeepSeekV4Thinking, Rule: ruleDeepSeekEnableThinking},
		// Any Claude model — strip OpenAI-only top-level params that
		// Anthropic rejects (stream_options, parallel_tool_calls, etc.).
		// Fires by MODEL NAME so it works even when the route's
		// provider_slug resolves to generic / claude_code / aws_bedrock
		// / vertex (all of which dispatch to an Anthropic-compatible
		// upstream that 400s on these fields).
		{Matcher: matchAnyClaude, Rule: ruleAnthropicStripOpenAIOnlyParams},
		{Matcher: matchKimi, Rule: ruleKimiToolCallIDs},
	})
}

// matchAnyClaude returns true for any Anthropic-served model, regardless
// of route. Used to apply Anthropic-specific param stripping even when
// the gateway-side provider resolution didn't pin to ProviderAnthropic
// (e.g. a model with no DB route falls back to ProviderGeneric).
func matchAnyClaude(model string) bool {
	return strings.HasPrefix(model, "claude-") ||
		strings.Contains(model, "-claude-") || // copilot-claude-*, bedrock-claude-*
		strings.HasPrefix(model, "anthropic-")
}

// matchDeepSeekV4Thinking matches DeepSeek thinking variants from V4+.
// Excludes R1 / deepseek-reasoner which auto-think on their own.
//
//   - "deepseek-v4-pro" / "deepseek-v4.5-pro" : pro variants
//   - "*-thinking" / "*-reasoning" / "*-extended" : explicit thinking suffixes
func matchDeepSeekV4Thinking(model string) bool {
	if !strings.Contains(model, "deepseek") {
		return false
	}
	// Already R1? Different rule handles it.
	if strings.Contains(model, "deepseek-reasoner") || strings.Contains(model, "deepseek-r1") {
		return false
	}
	return strings.Contains(model, "-thinking") ||
		strings.Contains(model, "-reasoning") ||
		strings.Contains(model, "-extended") ||
		strings.HasSuffix(model, "-pro") // deepseek-v4-pro etc.
}

// ruleDeepSeekEnableThinking injects reasoning_effort="high" when
// missing — DeepSeek V4 Pro stays in non-thinking mode without it.
// Idempotent: if the client (or another rule) already set
// reasoning_effort, we honour their choice.
var ruleDeepSeekEnableThinking = Rule{
	Name: "deepseek_enable_thinking",
	Applies: func(req *Request) bool {
		if req.Params == nil {
			return true
		}
		_, has := req.Params["reasoning_effort"]
		return !has
	},
	Apply: func(req *Request) {
		if req.Params == nil {
			req.Params = make(map[string]any)
		}
		req.Params["reasoning_effort"] = "high"
	},
}

// matchDeepSeekR1 matches the R1 reasoning model under any provider
// (DeepSeek, DeepInfra, OpenRouter, etc.).
func matchDeepSeekR1(model string) bool {
	return strings.Contains(model, "deepseek-reasoner") ||
		strings.Contains(model, "deepseek-r1")
}

// ruleDeepSeekR1StripTools strips tools + tool_choice. R1 returns
// 400 "tools not supported" if these are present.
var ruleDeepSeekR1StripTools = Rule{
	Name: "deepseek_r1_strip_tools",
	Applies: func(req *Request) bool {
		if len(req.Tools) > 0 {
			return true
		}
		if req.Params != nil {
			if _, ok := req.Params["tool_choice"]; ok {
				return true
			}
		}
		return false
	},
	Apply: func(req *Request) {
		req.Tools = nil
		if req.Params != nil {
			delete(req.Params, "tool_choice")
			delete(req.Params, "parallel_tool_calls")
		}
	},
}

// matchClaudeThinking matches any Claude model alias with "-thinking"
// or "-extended" suffix (the marker we use in gateway_models for
// adaptive-thinking variants).
func matchClaudeThinking(model string) bool {
	if !strings.HasPrefix(model, "claude-") {
		return false
	}
	return strings.Contains(model, "-thinking") ||
		strings.Contains(model, "-extended") ||
		strings.Contains(model, "-reasoning")
}

// ruleClaudeAddThinkingHeader appends the anthropic-beta header
// required to enable extended-thinking responses. Idempotent.
var ruleClaudeAddThinkingHeader = Rule{
	Name: "claude_add_thinking_header",
	Applies: func(req *Request) bool {
		if req.Headers == nil {
			return true
		}
		v, ok := req.Headers["anthropic-beta"]
		if !ok {
			return true
		}
		return !strings.Contains(v, "interleaved-thinking")
	},
	Apply: func(req *Request) {
		if req.Headers == nil {
			req.Headers = make(map[string]string, 1)
		}
		const tok = "interleaved-thinking-2025-05-14"
		if v, ok := req.Headers["anthropic-beta"]; ok && v != "" {
			req.Headers["anthropic-beta"] = v + "," + tok
		} else {
			req.Headers["anthropic-beta"] = tok
		}
	},
}
