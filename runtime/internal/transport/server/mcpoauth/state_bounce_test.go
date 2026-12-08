package mcpoauth

import "testing"

func TestOutwardOAuthState(t *testing.T) {
	s := &Service{
		pieceRedirectURL: "https://auth.fluxrt.dev/oauth/mcp/callback",
		redirectB:        "https://api.fluxrt.dev",
	}
	random := "abc123"
	out := s.outwardOAuthState(random)
	if out == random {
		t.Fatal("cloud daemon should encode public base in state")
	}
	if !stringsHasPrefix(out, random+".") {
		t.Fatalf("expected %q prefix, got %q", random+".", out)
	}

	local := &Service{
		pieceRedirectURL: "https://auth.fluxrt.dev/oauth/mcp/callback",
		redirectB:        "http://127.0.0.1:18642",
	}
	if got := local.outwardOAuthState(random); got == random {
		t.Fatal("loopback daemon on a non-default port must encode state, or the hosted bounce falls back to 127.0.0.1:8000")
	} else if !stringsHasPrefix(got, random+".") {
		t.Fatalf("expected %q prefix, got %q", random+".", got)
	}

	noBounce := &Service{redirectB: "https://api.fluxrt.dev"}
	if got := noBounce.outwardOAuthState(random); got != random {
		t.Fatalf("direct callback should not encode state, got %q", got)
	}
}

func stringsHasPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}
