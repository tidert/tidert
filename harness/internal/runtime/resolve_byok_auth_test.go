package runtime

import (
	"context"
	"testing"

	"github.com/tidert/tidert/runtime/pkg/harness/schema"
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
	apiKey, baseURL, resolved := e.resolveByokAuth(context.Background(), brain, "app", "u1")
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
	apiKey, baseURL, resolved := e.resolveByokAuth(context.Background(), brain, "app", "u1")
	if !resolved || apiKey != "cred-key" || baseURL != "http://cred-host/v1" {
		t.Errorf("got (%q, %q, %v), want the credential's own base_url when the app set none", apiKey, baseURL, resolved)
	}
}

type fakeAppSecrets map[string]string

func (f fakeAppSecrets) Get(appID, key string) (string, bool) {
	v, ok := f["app:"+appID+"/"+key]
	return v, ok
}

func (f fakeAppSecrets) GetForUser(userID, appID, key string) (string, bool) {
	v, ok := f[userID+":"+appID+"/"+key]
	return v, ok
}

func TestResolveByokAuth_TheAppSecretNamedInTheManifestIsTheKey(t *testing.T) {
	e := &Engine{AppSecrets: fakeAppSecrets{"u1:my-app/OPENAI_API_KEY": "sk-from-tide-secret-set"}}
	brain := schema.Brain{
		Provider: "openai",
		Config:   map[string]any{"api_key": "{{secret.OPENAI_API_KEY}}", "base_url": "https://api.openai.com/v1"},
	}
	apiKey, baseURL, _ := e.resolveByokAuth(context.Background(), brain, "my-app", "u1")
	if apiKey != "sk-from-tide-secret-set" || baseURL != "https://api.openai.com/v1" {
		t.Fatalf("got (%q, %q), want the key set with tide secret set and the app's base_url", apiKey, baseURL)
	}
}

func TestResolveByokAuth_AnotherUsersAppSecretIsNeverTheKey(t *testing.T) {
	e := &Engine{AppSecrets: fakeAppSecrets{"u2:my-app/OPENAI_API_KEY": "sk-of-u2", "app:my-app/OPENAI_API_KEY": "sk-of-u2"}}
	brain := schema.Brain{Provider: "openai", Config: map[string]any{"api_key": "{{secret.OPENAI_API_KEY}}"}}
	if apiKey, _, _ := e.resolveByokAuth(context.Background(), brain, "my-app", "u1"); apiKey != "" {
		t.Fatalf("apiKey = %q, want none: u1 has no key of its own", apiKey)
	}
}

func TestAppSecretName_NamesTheSecretTheManifestExpects(t *testing.T) {
	for raw, want := range map[string]string{
		"{{secret.OPENAI_API_KEY}}":   "OPENAI_API_KEY",
		"{{ secret.OPENAI_API_KEY }}": "OPENAI_API_KEY",
		"{{env.OPENAI_API_KEY}}":      "",
		"sk-literal":                  "",
	} {
		if got := appSecretName(schema.Brain{Config: map[string]any{"api_key": raw}}); got != want {
			t.Errorf("appSecretName(%q) = %q, want %q", raw, got, want)
		}
	}
}
