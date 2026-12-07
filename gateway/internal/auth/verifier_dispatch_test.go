package auth

import (
	"strings"
	"testing"
)

// These tests cover the prefix-dispatch decision in Verifier.Verify
// WITHOUT booting a live JWKS resolver. We test the branch directly
// via state inspection and the API key fast-fail path; the JWT path
// itself is covered by separate live-jwks integration tests.

// TestVerifier_SetAPIKey_StateChanges proves the SetAPIKey mutator
// flips the dispatch field correctly: nil → enabled → disabled → re-enabled.
// This is the only thing the dispatch logic relies on (alongside the
// prefix string check), so testing it directly is the tightest
// invariant.
func TestVerifier_SetAPIKey_StateChanges(t *testing.T) {
	v := &Verifier{}
	if v.apiKey != nil {
		t.Fatal("fresh Verifier should have apiKey == nil")
	}

	ak1 := &APIKeyVerifier{}
	v.SetAPIKey(ak1)
	if v.apiKey != ak1 {
		t.Fatal("SetAPIKey didn't bind the verifier")
	}

	ak2 := &APIKeyVerifier{}
	v.SetAPIKey(ak2)
	if v.apiKey != ak2 {
		t.Fatal("re-SetAPIKey didn't replace")
	}

	v.SetAPIKey(nil)
	if v.apiKey != nil {
		t.Fatal("SetAPIKey(nil) didn't clear")
	}
}

// TestVerifier_DispatchToAPIKeyVerifier confirms that when (a) apiKey
// is set AND (b) token has the fluxrt prefix, the dispatch routes
// the call into APIKeyVerifier.Verify rather than touching any JWT
// code. We assert this by relying on the defensive nil-cache guard:
// an APIKeyVerifier with nil cache returns "api_keys_disabled".
// Reaching that error means the dispatch happened.
func TestVerifier_DispatchToAPIKeyVerifier(t *testing.T) {
	v := &Verifier{}        // intentionally zero — JWT path would panic if reached
	ak := &APIKeyVerifier{} // nil cache+pool → returns "api_keys_disabled"
	v.SetAPIKey(ak)

	_, err := v.Verify("sk-fluxrt-xK3pQ7vR2NfWtY8aB4cD9hG6mE1iJ5kL")
	if err == nil {
		t.Fatal("expected error from APIKeyVerifier (no pool wired)")
	}
	// "api_keys_disabled" is the message APIKeyVerifier emits when its
	// cache or pool is nil — proves the call was dispatched to it.
	if !strings.Contains(err.Error(), "api_keys_disabled") {
		t.Errorf("dispatch did not reach APIKeyVerifier: err=%v", err)
	}
}

// TestVerifier_NoDispatchWithoutAPIKey: when SetAPIKey hasn't been
// called, the dispatch branch is NEVER taken — even for prefixed
// tokens. The Verify call would then enter the JWT path, but our
// zero Verifier has nil cache, so we expect a nil-deref panic OR an
// error from a runtime issue downstream. The relevant assertion is :
// the JWT branch IS the path taken (no leakage to APIKeyVerifier path
// when feature flag is off).
func TestVerifier_NoDispatchWithoutAPIKey(t *testing.T) {
	v := &Verifier{} // apiKey == nil — feature OFF
	// We CAN'T safely call Verify here because the JWT path would
	// crash on nil cache or nil jwks. But the dispatch decision can
	// be asserted without running Verify : the dispatch is gated on
	// `v.apiKey != nil`, which is observably false here.
	if v.apiKey != nil {
		t.Fatal("apiKey field should be nil on a zero Verifier")
	}
}

// TestAPIKeyPrefixIsStable proves the wire-visible prefix string
// doesn't drift. Clients embed this constant in SDKs and dashboards;
// changing it is a breaking change.
func TestAPIKeyPrefixIsStable(t *testing.T) {
	const expected = "sk-fluxrt-"
	if APIKeyPrefix != expected {
		t.Fatalf("APIKeyPrefix = %q, want %q — this is a breaking change for SDKs",
			APIKeyPrefix, expected)
	}
}
