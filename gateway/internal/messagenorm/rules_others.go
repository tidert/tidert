package messagenorm

// Rule sets for the remaining providers. Each one is intentionally
// minimal — the universal rules already cover the bulk of compatibility
// issues; we add per-provider entries here ONLY for documented quirks
// that surfaced in real prod traffic or upstream API documentation.
//
// New quirk discovered? Two paths:
//   1. Permanent fix: add a rule below (or in a new rules_<provider>.go
//      file) and ship via gateway-go binary update.
//   2. Hot patch without redeploy: insert a row in
//      `gateway_provider_quirks` (Phase 5); Normalize picks it up
//      within ~100 ms via cluster_sync NOTIFY.

func init() {
	// Groq is strict on tool schemas (rejects unknown fields). Universal
	// `strip_unknown_tool_call_fields` already cleans this up; add a
	// no-op chain so the registry has a sentinel entry for observability
	// metrics (shows "groq" in the per-provider label even if no rules
	// fired specifically for it).
	registry.setProviderRules(ProviderGroq, []Rule{
		ruleGroqStripSeed,
	})

	// Cerebras: similar to Groq, mostly inherits universal rules.
	// One known quirk: rejects `response_format` JSON object mode for
	// non-JSON-capable models. We don't normalise that (the daemon
	// knows the model capability).
	registry.setProviderRules(ProviderCerebras, []Rule{})

	// Together AI, Fireworks, DeepInfra, Hyperbolic, SambaNova:
	// strict OpenAI-compat. Universal rules cover them.
	registry.setProviderRules(ProviderTogether, []Rule{})
	registry.setProviderRules(ProviderFireworks, []Rule{})
	registry.setProviderRules(ProviderDeepInfra, []Rule{})
	registry.setProviderRules(ProviderHyperbolic, []Rule{})
	registry.setProviderRules(ProviderSambaNova, []Rule{})

	// Perplexity: rejects tool_calls on certain "sonar" models;
	// per-model rule (rules_models.go) handles tool stripping when
	// the model name starts with "sonar-".
	registry.setProviderRules(ProviderPerplexity, []Rule{})

	// xAI Grok: OpenAI-compat baseline.
	registry.setProviderRules(ProviderXAI, []Rule{})

	// Google Gemini (via OpenAI compat path): rejects empty assistant
	// content + has specific image format. Universal `ensure_content`
	// covers the empty-content case; image format we trust the daemon.
	registry.setProviderRules(ProviderGemini, []Rule{})

	// Cohere: chat API differs significantly from OpenAI but the
	// compat endpoint smooths most of it. No additional rules today.
	registry.setProviderRules(ProviderCohere, []Rule{})

	// Asian providers — mostly OpenAI-compat with minor quirks; rely
	// on universal baseline.
	registry.setProviderRules(ProviderZhipu, []Rule{})
	registry.setProviderRules(ProviderMoonshot, []Rule{})
	registry.setProviderRules(ProviderXiaomi, []Rule{})
	registry.setProviderRules(ProviderYi, []Rule{})

	// NVIDIA NIM: very strict schema, no advanced params. We strip
	// some uncommonly-supported flags.
	registry.setProviderRules(ProviderNVIDIA, []Rule{
		ruleNVIDIAStripUnsupportedParams,
	})

	// Infrastructure / self-hosted runtimes: pure OpenAI-compat
	// baseline. No quirks observed.
	registry.setProviderRules(ProviderReplicate, []Rule{})
	registry.setProviderRules(ProviderHuggingFace, []Rule{})
	registry.setProviderRules(ProviderVLLM, []Rule{})
	registry.setProviderRules(ProviderOllama, []Rule{})
	registry.setProviderRules(ProviderLlamaCPP, []Rule{})

	// Generic fallback (unknown slug): apply universal rules only.
	registry.setProviderRules(ProviderGeneric, []Rule{})
}

// ruleGroqStripSeed removes the `seed` param. Some Groq models accept
// it; others crash with "internal_error". Stripping is the safe play.
var ruleGroqStripSeed = Rule{
	Name: "groq_strip_seed",
	Applies: func(req *Request) bool {
		if req.Params == nil {
			return false
		}
		_, hasIt := req.Params["seed"]
		return hasIt
	},
	Apply: func(req *Request) {
		delete(req.Params, "seed")
	},
}

// ruleNVIDIAStripUnsupportedParams removes params NVIDIA NIM rejects:
// presence_penalty, frequency_penalty, logit_bias, logprobs.
var nvidiaBlockedParams = []string{
	"presence_penalty",
	"frequency_penalty",
	"logit_bias",
	"logprobs",
	"top_logprobs",
}

var ruleNVIDIAStripUnsupportedParams = Rule{
	Name: "nvidia_strip_unsupported_params",
	Applies: func(req *Request) bool {
		if req.Params == nil {
			return false
		}
		for _, k := range nvidiaBlockedParams {
			if _, ok := req.Params[k]; ok {
				return true
			}
		}
		return false
	},
	Apply: func(req *Request) {
		for _, k := range nvidiaBlockedParams {
			delete(req.Params, k)
		}
	},
}
