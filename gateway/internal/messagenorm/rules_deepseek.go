package messagenorm

// DeepSeek quirks:
//   - REQUIRES content field present on every message (universal rule
//     already handles this; we keep a provider check for clarity).
//   - The R1 reasoning model does NOT support tool calls; we strip
//     tools at the model-rule level (see rules_models.go) not here.
//   - reasoning_content field appears in responses; if the daemon
//     echoes assistant turns back into the next request, this field
//     leaks. DeepSeek tolerates extra fields in messages but other
//     providers don't — universal `openai_strip_vendor_extras`
//     handles cross-provider; here we ensure DeepSeek itself doesn't
//     receive it as Anthropic-style cache_control blocks.
//   - DeepSeek's `prefix_caching` is non-standard but DeepSeek ignores
//     when sent to others, so we leave it alone (provider-only).
//   - User messages with empty content (rare) are rejected; default to
//     a single-space placeholder.

func init() {
	registry.setProviderRules(ProviderDeepSeek, []Rule{
		ruleDeepSeekNonEmptyUserContent,
		// ruleDeepSeekStripCacheControl REMOVED — send-to-all policy.
		// cache_control flows to DeepSeek which currently warns but
		// accepts. Re-enable via runtime quirks DB if DeepSeek hard-rejects.
	})
}

// ruleDeepSeekNonEmptyUserContent ensures user messages have at least
// one character of content. Pure-tool-call sequences sometimes have
// empty user turns that DeepSeek rejects with "messages[N].content
// must be a non-empty string".
var ruleDeepSeekNonEmptyUserContent = Rule{
	Name: "deepseek_non_empty_user_content",
	Applies: func(req *Request) bool {
		for i := range req.Messages {
			if req.Messages[i].Role == "user" {
				if s, ok := req.Messages[i].Content.(string); ok && s == "" {
					return true
				}
			}
		}
		return false
	},
	Apply: func(req *Request) {
		for i := range req.Messages {
			if req.Messages[i].Role == "user" {
				if s, ok := req.Messages[i].Content.(string); ok && s == "" {
					req.Messages[i].Content = " "
				}
			}
		}
	},
}

// ruleDeepSeekStripCacheControl REMOVED — send-to-all cache_control
// policy. Daemon-side cache hints now flow universally to every
// provider. DeepSeek currently emits a warning but accepts; if it ever
// hard-rejects, the rule below is restorable via the runtime quirks DB
// (gateway_provider_quirks, Phase 5) without a binary redeploy. Kept
// as commented reference until the quirks DB has a structurally
// equivalent rule.
//
// (Original implementation removed; if you need to restore it, lift
// from git history at commit before send-to-all rollout.)
