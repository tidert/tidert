package bifrost

import (
	"context"
	"testing"
	"time"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

// A custom base URL used to decide the provider on its own, before the declared
// name was even read. Every self-hosted endpoint was therefore driven through
// the generic OpenAI-compatible provider - harmless for Ollama by coincidence,
// since its URL shape matches, but it meant a declared provider could never
// speak its own dialect and its per-key server URL was never read.

func TestResolveProvider_NamedProviderWinsOverACustomURL(t *testing.T) {
	got := ResolveProvider(&llm.ChatRequest{
		BYOK: true, Provider: "ollama", BaseURL: "http://localhost:11434",
	})
	if got != schemas.Ollama {
		t.Fatalf("ollama with a base URL → %s ; want %s", got, schemas.Ollama)
	}
}

func TestResolveProvider_UnknownNameWithAURLIsOpenAICompatible(t *testing.T) {
	// A custom provider entry means "an OpenAI-compatible endpoint I run", and
	// that is what the generic provider speaks.
	for _, name := range []string{"llmstudio", "github_copilot", ""} {
		got := ResolveProvider(&llm.ChatRequest{
			BYOK: true, Provider: name, BaseURL: "https://example.test/v1",
		})
		if got != schemas.VLLM {
			t.Fatalf("%q with a base URL → %s ; want %s", name, got, schemas.VLLM)
		}
	}
}

func TestResolveProvider_NamedProviderWithoutAURLIsUnchanged(t *testing.T) {
	if got := ResolveProvider(&llm.ChatRequest{BYOK: true, Provider: "anthropic"}); got != schemas.Anthropic {
		t.Fatalf("anthropic → %s ; want %s", got, schemas.Anthropic)
	}
	if got := ResolveProvider(&llm.ChatRequest{BYOK: true, Provider: "nope"}); got != schemas.OpenAI {
		t.Fatalf("unknown name with no URL → %s ; want %s", got, schemas.OpenAI)
	}
}

func TestResolveProvider_GatewayIgnoresEverything(t *testing.T) {
	got := ResolveProvider(&llm.ChatRequest{
		BYOK: false, Provider: "ollama", BaseURL: "http://localhost:11434",
	})
	if got != schemas.OpenAI {
		t.Fatalf("gateway mode → %s ; want %s", got, schemas.OpenAI)
	}
}

// Backend is only an override for provider names bifrost doesn't recognize -
// a real named provider (or a custom base URL) always wins over it.
func TestResolveProvider_BackendOverridesUnknownProviderName(t *testing.T) {
	got := ResolveProvider(&llm.ChatRequest{BYOK: true, Provider: "my-anthropic-proxy", Backend: "anthropic"})
	if got != schemas.Anthropic {
		t.Fatalf("unknown provider + anthropic backend → %s ; want %s", got, schemas.Anthropic)
	}
}

func TestResolveProvider_BackendIgnoredWhenNamedProviderResolves(t *testing.T) {
	// "ollama" already resolves on its own; a stray "anthropic" backend must
	// not hijack it.
	got := ResolveProvider(&llm.ChatRequest{BYOK: true, Provider: "ollama", Backend: "anthropic"})
	if got != schemas.Ollama {
		t.Fatalf("ollama + anthropic backend → %s ; want %s", got, schemas.Ollama)
	}
}

func TestResolveProvider_BackendIgnoredWhenCustomURLIsSet(t *testing.T) {
	// bifrost has no custom-endpoint key config for Anthropic; honoring the
	// backend here would silently hit api.anthropic.com instead of the
	// endpoint the user actually configured.
	got := ResolveProvider(&llm.ChatRequest{
		BYOK: true, Provider: "custom", Backend: "anthropic", BaseURL: "https://example.test/v1",
	})
	if got != schemas.VLLM {
		t.Fatalf("anthropic backend + custom URL → %s ; want %s (URL must win)", got, schemas.VLLM)
	}
}

// The copilot header/URL shim must fire from the declared Backend too, not
// just from a provider literally named "github_copilot" - a user can label
// their credential anything and still need the real Copilot wire dialect.
func TestApplyProviderProtocol_BackendTriggersCopilotShimRegardlessOfProviderName(t *testing.T) {
	bc, cancel := schemas.NewBifrostContextWithTimeout(context.Background(), time.Minute)
	defer cancel()
	applyProviderProtocol(bc, "my-copilot-cred", "github_copilot", true)

	path, _ := bc.Value(schemas.BifrostContextKeyURLPath).(string)
	if path != "/chat/completions" {
		t.Fatalf("URL path = %q, want /chat/completions", path)
	}
	headers, _ := bc.Value(schemas.BifrostContextKeyExtraHeaders).(map[string][]string)
	if len(headers["Copilot-Integration-Id"]) == 0 {
		t.Fatal("Copilot-Integration-Id header not set")
	}
}

func TestApplyProviderProtocol_NoShimWithoutCopilotBackendOrName(t *testing.T) {
	bc, cancel := schemas.NewBifrostContextWithTimeout(context.Background(), time.Minute)
	defer cancel()
	applyProviderProtocol(bc, "openai", "openai_compat", true)

	if bc.Value(schemas.BifrostContextKeyURLPath) != nil {
		t.Fatal("URL path should not be set for a non-copilot backend/provider")
	}
}

// The URL has to land on the field the resolved provider actually reads.
func TestGetKeysForProvider_URLLandsOnTheProvidersOwnConfig(t *testing.T) {
	a := newAccount(Config{})
	route := &routeInfo{BYOK: true, APIKey: "k", BaseURL: "http://localhost:11434/v1"}
	ctx := context.WithValue(context.Background(), ctxKeyRoute, route)

	keys, err := a.GetKeysForProvider(ctx, schemas.Ollama)
	if err != nil {
		t.Fatalf("ollama keys: %v", err)
	}
	if keys[0].OllamaKeyConfig == nil {
		t.Fatal("ollama key carries no OllamaKeyConfig, so the server URL is dropped")
	}
	if got := keys[0].OllamaKeyConfig.URL.GetValue(); got != "http://localhost:11434" {
		t.Fatalf("ollama URL = %q, want the base with /v1 trimmed", got)
	}

	keys, err = a.GetKeysForProvider(ctx, schemas.VLLM)
	if err != nil {
		t.Fatalf("vllm keys: %v", err)
	}
	if keys[0].VLLMKeyConfig == nil {
		t.Fatal("vllm key lost its VLLMKeyConfig")
	}
}
