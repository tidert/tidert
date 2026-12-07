package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lookupFrom(env map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := env[k]; return v, ok }
}

func TestExpandEnvRefs_PutsTheEnvironmentIntoTheFile(t *testing.T) {
	raw := "issuer: \"${ISSUER_URL}/auth/v1\"\nport: ${PORT:-8000}\nliteral: $${KEPT}\n# comment ${UNSET_IN_COMMENT}\n"
	got, err := expandEnvRefs([]byte(raw), lookupFrom(map[string]string{"ISSUER_URL": "https://id.example.com"}))
	if err != nil {
		t.Fatal(err)
	}
	want := "issuer: \"https://id.example.com/auth/v1\"\nport: 8000\nliteral: ${KEPT}\n# comment ${UNSET_IN_COMMENT}\n"
	if string(got) != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestExpandEnvRefs_RefusesAnUnsetVariable(t *testing.T) {
	_, err := expandEnvRefs([]byte("a: ${SECRET_HASH}\nb: ${EMPTY}\n"), lookupFrom(map[string]string{"EMPTY": ""}))
	if err == nil || !strings.Contains(err.Error(), "${EMPTY}, ${SECRET_HASH}") {
		t.Fatalf("an unset or empty variable must stop the load and be named, got %v", err)
	}
}

// A deployment lists its issuers in the file and keeps their URLs in the
// environment: what FLUXRT_* overrides cannot express (they set one value).
func TestLoad_ExpandsTheEnvironmentInLists(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "runtime.yaml")
	body := `server:
  host: 127.0.0.1
auth:
  enabled: true
  issuers:
    - id: first
      issuer: "${FIRST_ISSUER}/auth/v1"
      jwks_url: "${FIRST_ISSUER}/auth/v1/.well-known/jwks.json"
      audience: authenticated
      subject_prefix: "first:"
      apps: [one]
    - id: second
      issuer: "${SECOND_ISSUER}/auth/v1"
      jwks_url: "${SECOND_ISSUER}/auth/v1/.well-known/jwks.json"
      audience: authenticated
      subject_prefix: "second:"
      apps: [two]
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FIRST_ISSUER", "https://one.example.com")
	t.Setenv("SECOND_ISSUER", "https://two.example.com")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Auth.Issuers) != 2 || cfg.Auth.Issuers[1].Issuer != "https://two.example.com/auth/v1" {
		t.Fatalf("issuers not expanded: %+v", cfg.Auth.Issuers)
	}
}
