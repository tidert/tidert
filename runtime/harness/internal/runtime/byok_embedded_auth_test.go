package runtime

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

// An app declares `api_key: "{{env.OPENAI_API_KEY}}"`. With no such variable
// set, the expression resolves to itself, and BYOK used to hand that literal to
// the provider: the user saw "provider API error (status 401)" and was told to
// sign in to FluxRT again, while the real answer was that their own key had
// never been consulted.

func TestEmbeddedAuthIgnoresAnUnresolvedTemplate(t *testing.T) {
	b := schema.Brain{Config: map[string]any{
		"api_key":  "{{env.OPENAI_API_KEY}}",
		"base_url": "https://api.openai.com/v1",
	}}
	key, base := extractEmbeddedAuth(b)
	if key != "" {
		t.Fatalf("api key = %q, want empty so the vault is consulted", key)
	}
	if base != "https://api.openai.com/v1" {
		t.Fatalf("base_url = %q, want it kept", base)
	}
}

func TestEmbeddedAuthKeepsARealKey(t *testing.T) {
	b := schema.Brain{Config: map[string]any{"api_key": "sk-live-abc"}}
	if key, _ := extractEmbeddedAuth(b); key != "sk-live-abc" {
		t.Fatalf("api key = %q, want sk-live-abc", key)
	}
}

func TestEmbeddedAuthIgnoresAnUnresolvedCredentialField(t *testing.T) {
	b := schema.Brain{Credential: map[string]any{"api_key": "{{secrets.OPENAI}}"}}
	if key, _ := extractEmbeddedAuth(b); key != "" {
		t.Fatalf("api key = %q, want empty", key)
	}
}

func TestUnresolvedTemplateOnlyMatchesWholePlaceholders(t *testing.T) {
	for _, s := range []string{"{{env.X}}", "{{secrets.Y}}"} {
		if !unresolvedTemplate(s) {
			t.Fatalf("%q should read as unresolved", s)
		}
	}
	for _, s := range []string{"sk-{{live}}", "", "sk-abc", "{{unclosed"} {
		if unresolvedTemplate(s) {
			t.Fatalf("%q should not read as unresolved", s)
		}
	}
}
