package expr

import "testing"

func TestRefs_DirectSecretCollected(t *testing.T) {
	e := NewEngine()
	e.Register("secret", SecretResolver(nil))
	if _, err := e.ResolveString(`{{secret.API_TOKEN}}`); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	got := e.Refs()
	if len(got) != 1 || got[0].Namespace != "secret" || got[0].Name != "API_TOKEN" {
		t.Fatalf("Refs() = %+v", got)
	}
}

func TestRefs_InsidePromptNotCollected(t *testing.T) {
	e := NewEngine()
	e.Register("secret", SecretResolver(nil))
	e.Register("prompt", ResolverFunc(func([]string) (string, error) {
		return "example: {{secret.TELEGRAM_BOT_TOKEN}}", nil
	}))
	if _, err := e.ResolveString(`{{prompt.system}}`); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got := e.Refs(); len(got) != 0 {
		t.Fatalf("Refs() = %+v, want none", got)
	}
}

func TestRefs_InsideIncludeStillCollected(t *testing.T) {
	e := NewEngine()
	e.Register("secret", SecretResolver(nil))
	e.SetIncludeResolver(includeFunc(func(string) (string, error) {
		return `token: "{{secret.GITHUB_TOKEN}}"`, nil
	}))
	if _, err := e.ResolveString(`{{include:fragments/brain.yaml}}`); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	got := e.Refs()
	if len(got) != 1 || got[0].Name != "GITHUB_TOKEN" {
		t.Fatalf("Refs() = %+v", got)
	}
}

func TestRefs_FallbackAlternativesCollected(t *testing.T) {
	e := NewEngine()
	e.Register("secret", SecretResolver(nil))
	e.Register("env", EnvResolver())
	if _, err := e.ResolveString(`{{secret.API_TOKEN ?? env.API_TOKEN ?? 'dev'}}`); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	has := func(ns, name string) bool {
		for _, r := range e.Refs() {
			if r.Namespace == ns && r.Name == name {
				return true
			}
		}
		return false
	}
	if !has("secret", "API_TOKEN") || !has("env", "API_TOKEN") {
		t.Fatalf("Refs() = %+v, want secret+env API_TOKEN", e.Refs())
	}
}

type includeFunc func(string) (string, error)

func (f includeFunc) ResolveInclude(path string) (string, error) { return f(path) }
