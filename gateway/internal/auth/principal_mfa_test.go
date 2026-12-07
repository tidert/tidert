package auth

import (
	"sync"
	"testing"

	"github.com/golang-jwt/jwt/v5"
)

func TestAdminSecondFactor_NotedThenRequired(t *testing.T) {
	without := &Principal{UserID: "paul", Roles: []string{"admin"}, RawClaims: map[string]any{}}
	with := &Principal{UserID: "paul", Roles: []string{"admin"}, RawClaims: map[string]any{"mfa": true}}
	if AdminSecondFactorMissing(without, "/v1/admin/providers") {
		t.Fatal("until it is required, a session without the second factor is only noted")
	}
	t.Setenv("GATEWAY_ADMIN_REQUIRE_MFA", "true")
	if !AdminSecondFactorMissing(without, "/v1/admin/providers") {
		t.Fatal("once required, a session without the second factor is refused")
	}
	if AdminSecondFactorMissing(with, "/v1/admin/providers") {
		t.Fatal("a session that confirmed its second factor keeps working")
	}
	if !AdminSecondFactorMissing(nil, "/v1/admin/providers") {
		t.Fatal("no session, no second factor")
	}
}

func TestVerifier_AnEndlessTokenIsNotedOnce(t *testing.T) {
	endlessTokensSeen = sync.Map{}
	claims := jwt.MapClaims{"sub": "paul", "type": "access", "jti": "old-endless"}
	noteEndlessToken(claims)
	noteEndlessToken(claims)
	n := 0
	endlessTokensSeen.Range(func(_, _ any) bool { n++; return true })
	if n != 1 {
		t.Fatalf("each endless token is noted once: %d", n)
	}
}
