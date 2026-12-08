package runtime

import (
	"context"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

type fakeCredResolver struct {
	apiKey, baseURL string
	ok              bool
}

func (f fakeCredResolver) Lookup(context.Context, string, string) (string, string, bool) {
	return f.apiKey, f.baseURL, f.ok
}

// Reproduces the h06 hook-stress finding: an app declares its own base_url
// (a specific self-hosted endpoint) but the user has a stored credential for
// the same provider name - the credential's base_url used to win
// unconditionally, silently redirecting every request away from the
// endpoint the app actually asked for. Confirmed live: an app pointed at a
// deliberately unreachable base_url completed successfully anyway, because
// the stored ollama credential's (working) base_url quietly overrode it.
func TestResolveByokAuth_AppBaseURLWinsOverCredential(t *testing.T) {
	e := &Engine{CredResolver: fakeCredResolver{apiKey: "cred-key", baseURL: "http://cred-host/v1", ok: true}}
	brain := schema.Brain{
		Provider: "ollama",
		Config:   map[string]any{"api_key": "embedded-key", "base_url": "http://app-declared-host/v1"},
	}
	apiKey, baseURL, resolved := e.resolveByokAuth(context.Background(), brain, "u1")
	if !resolved {
		t.Fatal("resolved = false, want true")
	}
	if apiKey != "cred-key" {
		t.Errorf("apiKey = %q, want the resolved credential's key (centrally managed)", apiKey)
	}
	if baseURL != "http://app-declared-host/v1" {
		t.Errorf("baseURL = %q, want the app's own declared base_url preserved", baseURL)
	}
}

func TestResolveByokAuth_CredentialBaseURLFillsInWhenAppDeclaresNone(t *testing.T) {
	e := &Engine{CredResolver: fakeCredResolver{apiKey: "cred-key", baseURL: "http://cred-host/v1", ok: true}}
	brain := schema.Brain{Provider: "ollama", Config: map[string]any{}}
	apiKey, baseURL, resolved := e.resolveByokAuth(context.Background(), brain, "u1")
	if !resolved || apiKey != "cred-key" || baseURL != "http://cred-host/v1" {
		t.Errorf("got (%q, %q, %v), want the credential's own base_url when the app set none", apiKey, baseURL, resolved)
	}
}
