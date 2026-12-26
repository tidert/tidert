package config

import "testing"

func TestAuditPrefixes(t *testing.T) {
	t.Setenv("TIDE_GATEWAY_AUDIT_PREFIXES", "")
	if got := Load().AuditPrefixes; len(got) != 5 || got[0] != "/admin/" {
		t.Fatalf("default = %v", got)
	}
	t.Setenv("TIDE_GATEWAY_AUDIT_PREFIXES", "off")
	if got := Load().AuditPrefixes; got != nil {
		t.Fatalf("off = %v", got)
	}
	t.Setenv("TIDE_GATEWAY_AUDIT_PREFIXES", "/admin/,/v1/me/")
	if got := Load().AuditPrefixes; len(got) != 2 || got[1] != "/v1/me/" {
		t.Fatalf("custom = %v", got)
	}
}
