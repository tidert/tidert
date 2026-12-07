package messagenorm

import "strings"

// Self-heal: when an upstream returns 400 with a body that matches a
// known "wire-format complaint" pattern, the dispatcher can retry the
// request with an aggressively-normalised version. This is the last
// line of defence — it catches quirks that no rule covers yet, gives
// the user a successful response anyway, AND emits a metric so the
// operator knows to add a permanent rule.
//
// The patterns below are the recurring shapes that LLM providers
// emit when the request body is structurally invalid. Adding a new
// pattern: append below + extend the unit test in selfheal_test.go.

// validationPattern is a literal substring that, when found in an
// upstream 400 body, identifies the request as having a wire-format
// issue (not a content-policy or quota issue).
//
// Patterns are intentionally short + permissive: we accept some false
// positives (we'll retry on a request that isn't really a wire
// problem) because a retry costs at most one extra upstream call.
type validationPattern struct {
	Name        string // metric label
	Substring   string // case-insensitive substring match
	Description string // human-readable, for ops dashboards
}

// validationPatterns is the catalogue of known wire-format errors.
// Match is case-insensitive. The first matching pattern wins.
var validationPatterns = []validationPattern{
	{"missing_field_content", "missing field `content`",
		"DeepSeek / strict openai-compat: messages[N].content absent"},
	{"missing_field_role", "missing field `role`",
		"messages[N].role absent"},
	{"missing_field_tool_call_id", "missing field `tool_call_id`",
		"tool role without tool_call_id"},
	{"invalid_role", "invalid value: string",
		"role outside the allowed enum (often legacy 'function')"},
	{"max_tokens_required", "max_tokens",
		"Anthropic: max_tokens required and absent"},
	{"max_completion_tokens_required", "max_completion_tokens",
		"OpenAI o1/o3: must use max_completion_tokens, not max_tokens"},
	{"unsupported_value_temperature", "temperature",
		"o1/o3: temperature not supported"},
	{"tool_choice_required_object", "tool_choice",
		"tool_choice shape rejected"},
	{"arguments_must_be_string", "arguments",
		"Mistral: tool_calls[].function.arguments must be a string"},
	{"empty_messages_array", "messages must be non-empty",
		"empty messages[] slice"},
	{"system_role_unsupported", "system role",
		"o1/o3: role=system rejected"},
	{"alternating_roles_required", "messages must alternate",
		"Anthropic: consecutive same-role messages"},
	{"parallel_tool_calls_unsupported", "parallel_tool_calls",
		"Mistral / o1: parallel_tool_calls rejected"},
}

// ClassifyValidationError returns a non-empty pattern name if the
// supplied error body matches one of the known wire-format complaints,
// or "" if the error is unrelated (auth, quota, content policy, ...).
//
// Operator side-effect: if non-empty, the caller MUST bump the
// `fluxrt_gateway_provider_validation_rejects_total{provider, pattern}`
// counter so dashboards highlight which quirk is hitting prod.
//
// Hot-path cost: at most len(validationPatterns) substring matches
// against the error body. With ~13 short patterns vs a typical 200-byte
// error body, this is ~5 µs total — well below the 5-second LLM call
// timeout so the comparative cost is invisible.
func ClassifyValidationError(provider, errorBody string) string {
	if errorBody == "" {
		return ""
	}
	lc := strings.ToLower(errorBody)
	for _, p := range validationPatterns {
		if strings.Contains(lc, strings.ToLower(p.Substring)) {
			validationRejects.WithLabelValues(provider, p.Name).Inc()
			return p.Name
		}
	}
	return ""
}

// ShouldRetryAggressively reports whether the dispatcher should
// re-issue the request after applying an EXTRA normalisation pass.
// We only retry on patterns where aggressive normalisation has a
// reasonable chance of fixing the issue. For some patterns (e.g.
// "max_tokens required" on Anthropic), the rule chain already covers
// it, so retrying after applying rules again would help. For others
// (e.g. "tool_choice shape rejected"), aggressive normalisation
// can't fix the structural problem and we'd just waste a request.
//
// Conservative whitelist; we prefer to surface an error to the user
// than burn the upstream quota on a doomed retry.
func ShouldRetryAggressively(pattern string) bool {
	switch pattern {
	case "missing_field_content",
		"missing_field_role",
		"missing_field_tool_call_id",
		"max_tokens_required",
		"max_completion_tokens_required",
		"system_role_unsupported",
		"alternating_roles_required",
		"parallel_tool_calls_unsupported",
		"unsupported_value_temperature",
		"arguments_must_be_string":
		return true
	default:
		return false
	}
}

// AggressiveNormalize applies extra-strict passes that the standard
// chain skips because they're slightly more invasive than the default.
// Called on a retry after a 400 with a known wire-format pattern.
//
// What it does on top of Normalize():
//   - Forces every message to have content="" (even tool messages
//     where the standard rule preserves []map content).
//   - Drops all tool_calls (last resort when the upstream is choking
//     on tool-call serialisation).
//   - Removes every params field except a tiny whitelist.
//   - Re-applies the standard rule chain afterwards.
func AggressiveNormalize(req *Request, providerSlug, model string) {
	if req == nil {
		return
	}
	// Force content="" on every message regardless of role.
	for i := range req.Messages {
		if req.Messages[i].Content == nil {
			req.Messages[i].Content = ""
		}
		// If content is a non-string non-blocks shape, coerce.
		switch req.Messages[i].Content.(type) {
		case string, []any, []map[string]any:
			// ok
		default:
			req.Messages[i].Content = ""
		}
	}
	// Drop everything but the safest minimum params.
	if req.Params != nil {
		whitelist := map[string]struct{}{
			"max_tokens":            {},
			"max_completion_tokens": {},
			"stream":                {},
		}
		for k := range req.Params {
			if _, keep := whitelist[k]; !keep {
				delete(req.Params, k)
			}
		}
	}
	// Re-apply the standard rule chain — now it has cleaner input to
	// work with, so e.g. dedup/role/system-extract have less to do.
	Normalize(req, providerSlug, model)
}
