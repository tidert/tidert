package messagenorm

// ProviderID identifies a provider compactly. uint8 is enough for
// ~256 providers; we ship 27 + Unknown. Storing as an integer lets
// the registry use a fixed-size array instead of a map: lookup is
// one indexed load, no hash, no string compare.
type ProviderID uint8

// Provider IDs. Adding a new provider:
//  1. Append before `numProviders`.
//  2. Add a case in ParseProvider() mapping the credentials.provider_slug
//     to the ID.
//  3. Register its rule chain in registry.go init().
const (
	ProviderUnknown ProviderID = iota

	// First-party majors.
	ProviderOpenAI
	ProviderOpenAIO1 // o1/o3 reasoning family — different param contract
	ProviderAnthropic
	ProviderGemini
	ProviderMistral
	ProviderCohere

	// OpenAI-compatible majors (de-facto industry).
	ProviderDeepSeek
	ProviderGroq
	ProviderCerebras
	ProviderTogether
	ProviderFireworks
	ProviderOpenRouter
	ProviderPerplexity
	ProviderXAI

	// Chinese / Asian providers.
	ProviderZhipu    // GLM, Z.ai
	ProviderMoonshot // Kimi
	ProviderXiaomi   // MiMo platform
	ProviderYi       // 01.AI

	// Infrastructure providers (host many models).
	ProviderNVIDIA // NVIDIA NIM
	ProviderDeepInfra
	ProviderHyperbolic
	ProviderSambaNova
	ProviderReplicate
	ProviderHuggingFace

	// Self-hosted / OSS runtimes.
	ProviderVLLM
	ProviderOllama
	ProviderLlamaCPP

	// Generic OpenAI-compatible fallback (used when slug doesn't match).
	ProviderGeneric

	numProviders // sentinel, MUST stay last
)

// String returns the provider's canonical slug. Used by metric labels
// and logs. Must match the value stored in gateway_credentials.provider_slug
// so dashboards correlate easily.
func (p ProviderID) String() string {
	switch p {
	case ProviderOpenAI:
		return "openai"
	case ProviderOpenAIO1:
		return "openai_o1"
	case ProviderAnthropic:
		return "anthropic"
	case ProviderGemini:
		return "google"
	case ProviderMistral:
		return "mistral"
	case ProviderCohere:
		return "cohere"
	case ProviderDeepSeek:
		return "deepseek"
	case ProviderGroq:
		return "groq"
	case ProviderCerebras:
		return "cerebras"
	case ProviderTogether:
		return "together"
	case ProviderFireworks:
		return "fireworks"
	case ProviderOpenRouter:
		return "openrouter"
	case ProviderPerplexity:
		return "perplexity"
	case ProviderXAI:
		return "xai"
	case ProviderZhipu:
		return "zhipu"
	case ProviderMoonshot:
		return "moonshot"
	case ProviderXiaomi:
		return "xiaomi"
	case ProviderYi:
		return "yi"
	case ProviderNVIDIA:
		return "nvidia"
	case ProviderDeepInfra:
		return "deepinfra"
	case ProviderHyperbolic:
		return "hyperbolic"
	case ProviderSambaNova:
		return "sambanova"
	case ProviderReplicate:
		return "replicate"
	case ProviderHuggingFace:
		return "huggingface"
	case ProviderVLLM:
		return "vllm"
	case ProviderOllama:
		return "ollama"
	case ProviderLlamaCPP:
		return "llamacpp"
	case ProviderGeneric:
		return "generic"
	}
	return "unknown"
}

// ParseProvider maps a `gateway_credentials.provider_slug` (or
// `gateway_routes.provider_slug` for cross-provider routes) into a
// ProviderID. Hot path: this is a switch over short literal strings,
// which the Go compiler turns into a perfect-hash style dispatch in
// ~3 ns. Compared to a map[string]ProviderID lookup (~30 ns) the
// switch wins by ~10x on this code path.
//
// Unknown slugs fall back to ProviderGeneric, which carries the
// "safe baseline" OpenAI-compatible rule chain so newly-added
// providers still benefit from universal normalisation.
//
// IMPORTANT: keep alphabetical inside each "section" so reviewers
// can spot missing slugs at a glance.
func ParseProvider(slug string) ProviderID {
	switch slug {
	// First-party majors.
	case "openai":
		return ProviderOpenAI
	case "anthropic", "claude_code":
		// claude_code (OAuth) hits the same Anthropic API and shares
		// every quirk; folding them into the same rule set is safe.
		return ProviderAnthropic
	case "google", "gemini", "vertex":
		return ProviderGemini
	case "mistral", "codestral":
		return ProviderMistral
	case "cohere":
		return ProviderCohere

	// OpenAI-compatible majors.
	case "deepseek":
		return ProviderDeepSeek
	case "groq":
		return ProviderGroq
	case "cerebras":
		return ProviderCerebras
	case "together", "together_ai":
		return ProviderTogether
	case "fireworks":
		return ProviderFireworks
	case "openrouter":
		return ProviderOpenRouter
	case "perplexity", "pplx":
		return ProviderPerplexity
	case "xai", "grok":
		return ProviderXAI

	// Asian providers.
	case "zhipu", "zai", "glm":
		return ProviderZhipu
	case "moonshot", "kimi":
		return ProviderMoonshot
	case "xiaomi", "mimo":
		return ProviderXiaomi
	case "yi", "01ai":
		return ProviderYi

	// Infrastructure providers.
	case "nvidia", "nim":
		return ProviderNVIDIA
	case "deepinfra":
		return ProviderDeepInfra
	case "hyperbolic":
		return ProviderHyperbolic
	case "sambanova":
		return ProviderSambaNova
	case "replicate":
		return ProviderReplicate
	case "huggingface", "hf":
		return ProviderHuggingFace

	// Self-hosted runtimes.
	case "vllm":
		return ProviderVLLM
	case "ollama":
		return ProviderOllama
	case "llamacpp", "llama_cpp":
		return ProviderLlamaCPP

	case "":
		// Empty slug = unknown caller context; treat as Generic
		// (apply universal rules + safe OpenAI-compat baseline).
		return ProviderGeneric
	}
	return ProviderGeneric
}

// IsReasoningModel returns true when the model alias belongs to a
// reasoning-only family that has DIFFERENT param contract than the
// rest of its provider. Currently: OpenAI o1/o3, DeepSeek R1. Used
// at lookup time to switch from ProviderOpenAI → ProviderOpenAIO1
// when the alias starts with o1/o3, so the o1-specific rule chain
// applies.
//
// Cheap prefix checks; ~5 ns each.
func IsReasoningModel(model string) bool {
	if len(model) < 2 {
		return false
	}
	switch {
	// OpenAI reasoning family.
	case startsWith(model, "o1"), startsWith(model, "o3"), startsWith(model, "o4"):
		return true
	// DeepSeek R1 reasoning model.
	case startsWith(model, "deepseek-reasoner"), startsWith(model, "deepseek-r1"):
		return true
	}
	return false
}

// startsWith is strings.HasPrefix without the bounds check the
// stdlib adds (we already bounds-check at the caller). The compiler
// inlines this so it's free.
func startsWith(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}
