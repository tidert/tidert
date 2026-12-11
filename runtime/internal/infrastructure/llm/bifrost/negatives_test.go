package bifrost

import (
	"context"
	"errors"
	"testing"

	schemas "github.com/maximhq/bifrost/core/schemas"

	"github.com/tidert/tidert/runtime/internal/infrastructure/llm"
)

func TestAccountNegatives_BYOKMissingAPIKey(t *testing.T) {
	acc := newAccount(Config{})
	ctx := context.WithValue(context.Background(), ctxKeyRoute, &routeInfo{
		BYOK:   true,
		APIKey: "",
	})
	_, err := acc.GetKeysForProvider(ctx, schemas.Anthropic)
	if err == nil {
		t.Fatal("expected error : BYOK without APIKey must fail")
	}
	if !contains(err.Error(), "APIKey") && !contains(err.Error(), "api") {
		t.Errorf("error should mention missing APIKey, got: %v", err)
	}
}

func TestAccountNegatives_GatewayMissingUserJWT(t *testing.T) {
	acc := newAccount(Config{})
	ctx := context.WithValue(context.Background(), ctxKeyRoute, &routeInfo{
		BYOK:    false,
		UserJWT: "",
	})
	_, err := acc.GetKeysForProvider(ctx, schemas.OpenAI)
	if err == nil {
		t.Fatal("expected error : gateway routing without UserJWT must fail")
	}
	if !contains(err.Error(), "UserJWT") && !contains(err.Error(), "jwt") {
		t.Errorf("error should mention missing UserJWT, got: %v", err)
	}
}

func TestAccountNegatives_NoRouteInfoInContext(t *testing.T) {
	acc := newAccount(Config{})
	_, err := acc.GetKeysForProvider(context.Background(), schemas.Anthropic)
	if err == nil {
		t.Fatal("expected error when ctx has no route info")
	}
}

func TestAccountNegatives_BYOKDoesNotLeakUserJWT(t *testing.T) {
	acc := newAccount(Config{})
	ctx := context.WithValue(context.Background(), ctxKeyRoute, &routeInfo{
		BYOK:    true,
		APIKey:  "sk-ant-real-key",
		UserJWT: "this-jwt-must-not-leak-to-anthropic",
	})
	keys, err := acc.GetKeysForProvider(ctx, schemas.Anthropic)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 {
		t.Fatalf("keys: %d", len(keys))
	}
	k := keys[0]
	if k.Value.Val != "sk-ant-real-key" {
		t.Errorf("BYOK path selected the wrong value: %q", k.Value.Val)
	}
	if k.Value.Val == "this-jwt-must-not-leak-to-anthropic" {
		t.Fatal("SECURITY : UserJWT leaked to direct provider path")
	}
	if k.ID != "direct" {
		t.Errorf("BYOK key.ID should be 'direct', got %q", k.ID)
	}
}

func TestAccountNegatives_GatewayUsesUserJWTNotAPIKey(t *testing.T) {
	acc := newAccount(Config{})
	ctx := context.WithValue(context.Background(), ctxKeyRoute, &routeInfo{
		BYOK:    false,
		UserJWT: "user-jwt-token-here",
		APIKey:  "sk-this-should-not-be-used",
	})
	keys, err := acc.GetKeysForProvider(ctx, schemas.OpenAI)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 {
		t.Fatalf("keys: %d", len(keys))
	}
	if keys[0].Value.Val != "user-jwt-token-here" {
		t.Errorf("gateway path selected wrong value: %q", keys[0].Value.Val)
	}
	if keys[0].ID != "gateway" {
		t.Errorf("gateway key.ID should be 'gateway', got %q", keys[0].ID)
	}
}

func TestAccountNegatives_ResolveProvider_GatewayWhenNotBYOK(t *testing.T) {
	for _, name := range []string{"anthropic", "openai", "cohere", "mistral", "groq", "fireworks", "ollama"} {
		got := ResolveProvider(&llm.ChatRequest{BYOK: false, Provider: name})
		if got != schemas.OpenAI {
			t.Errorf("BYOK=false, Provider=%q → %s ; expected OpenAI gateway", name, got)
		}
	}
}

func TestAccountNegatives_ResolveProvider_BYOKHonoursProviderName(t *testing.T) {
	cases := []struct {
		name string
		want schemas.ModelProvider
	}{
		{"anthropic", schemas.Anthropic},
		{"openai", schemas.OpenAI},
		{"cohere", schemas.Cohere},
		{"mistral", schemas.Mistral},
		{"gemini", schemas.Gemini},
		{"ollama", schemas.Ollama},
		{"xai", schemas.XAI},
		{"grok", schemas.XAI},
	}
	for _, c := range cases {
		got := ResolveProvider(&llm.ChatRequest{BYOK: true, Provider: c.name})
		if got != c.want {
			t.Errorf("BYOK Provider=%q → %s ; want %s", c.name, got, c.want)
		}
	}
}

func TestAccount_NoProviderIsStartedBeforeItIsUsed(t *testing.T) {
	provs, err := newAccount(Config{}).GetConfiguredProviders()
	if err != nil || len(provs) != 0 {
		t.Fatalf("providers started up front: %v %v", provs, err)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

var _ = errors.New
