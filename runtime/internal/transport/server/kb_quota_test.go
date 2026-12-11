package server

import (
	"net/http/httptest"
	"testing"

	"github.com/tidert/tidert/runtime/internal/platform/config"
)

func testQuotas() config.Quotas {
	return config.Quotas{DefaultPlan: "free", Plans: map[string]config.QuotaPlan{
		"free": {KnowledgeMaxDocBytes: 3 * mib, KnowledgeMaxTotalBytes: 30 * mib, KnowledgeMaxDocs: 30, KnowledgeMaxBases: 1, KnowledgeMaxWebsitePages: 25, BundleMaxFileBytes: 1 * mib, BundleMaxTotalBytes: 10 * mib},
		"pro":  {KnowledgeMaxDocBytes: 50 * mib, KnowledgeMaxTotalBytes: 5 * gib, KnowledgeMaxDocs: 5000, KnowledgeMaxBases: 50, KnowledgeMaxWebsitePages: 1000, BundleMaxFileBytes: 25 * mib, BundleMaxTotalBytes: 500 * mib},
		"max":  {KnowledgeMaxDocBytes: 50 * mib, KnowledgeMaxTotalBytes: 25 * gib, KnowledgeMaxDocs: 25000, KnowledgeMaxBases: 200, KnowledgeMaxWebsitePages: 5000, BundleMaxFileBytes: 50 * mib, BundleMaxTotalBytes: 2 * gib},
	}}
}

func TestQuotaPlanName_UnknownPlansGetTheDefault(t *testing.T) {
	d := &Daemon{cfg: &config.Config{Quotas: testQuotas()}}
	for in, want := range map[string]string{"": "free", "free": "free", "pro": "pro", "PRO": "pro", "max": "max", "bogus": "free", "enterprise": "free"} {
		if got := d.quotaPlanName(in); got != want {
			t.Errorf("quotaPlanName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestKBQuotaOverDoc(t *testing.T) {
	q := kbQuotaOf(testQuotas().Plans["free"])

	// Oversized single document is refused.
	if msg := q.overDoc(0, 0, 4*mib); msg == "" {
		t.Error("expected an oversized-document refusal, got none")
	}
	// A document that would push total over the cap is refused.
	if msg := q.overDoc(29*mib, 1, 2*mib); msg == "" {
		t.Error("expected a total-size refusal, got none")
	}
	// At the document-count cap, one more is refused.
	if msg := q.overDoc(0, 30, 1); msg == "" {
		t.Error("expected a document-count refusal, got none")
	}
	// Comfortably within every limit: allowed.
	if msg := q.overDoc(1*mib, 5, 1*mib); msg != "" {
		t.Errorf("expected allow, got refusal: %q", msg)
	}
}

func TestKBQuotaOverKB(t *testing.T) {
	q := kbQuotaOf(testQuotas().Plans["free"])
	if msg := q.overKB(0); msg != "" {
		t.Errorf("first KB should be allowed, got %q", msg)
	}
	if msg := q.overKB(1); msg == "" {
		t.Error("second KB on free should be refused")
	}
}

func TestKBQuotaUnlimitedNeverBlocks(t *testing.T) {
	q := kbQuotaUnlimited
	if msg := q.overDoc(1<<40, 1_000_000, 1<<40); msg != "" {
		t.Errorf("unlimited must never refuse a document, got %q", msg)
	}
	if msg := q.overKB(1_000_000); msg != "" {
		t.Errorf("unlimited must never refuse a KB, got %q", msg)
	}
}

func TestKBQuotaFor(t *testing.T) {
	d := &Daemon{cfg: &config.Config{Quotas: testQuotas()}}
	d.cfg.Auth.Enabled = true

	// Non-admin free user → free quota (real block path).
	freeClaims := &VerifierClaims{UserID: "u_free", Raw: map[string]any{"plan_tier": "free"}}
	r := httptest.NewRequest("GET", "/api/kb/usage", nil)
	r = r.WithContext(withClaims(withUserID(r.Context(), "u_free"), freeClaims))
	if plan, q := d.kbQuotaFor(r); plan != "free" || q != kbQuotaOf(testQuotas().Plans["free"]) {
		t.Fatalf("free user: got plan=%q quota=%+v", plan, q)
	}

	// Admin role → unlimited, whatever the plan says.
	adminClaims := &VerifierClaims{UserID: "u_admin", Roles: []string{"admin"}, Raw: map[string]any{"plan_tier": "free"}}
	r2 := httptest.NewRequest("GET", "/api/kb/usage", nil)
	r2 = r2.WithContext(withClaims(withUserID(r2.Context(), "u_admin"), adminClaims))
	if plan, q := d.kbQuotaFor(r2); q != kbQuotaUnlimited {
		t.Fatalf("admin should be unlimited, got plan=%q quota=%+v", plan, q)
	}

	// Wildcard permission → unlimited.
	starClaims := &VerifierClaims{UserID: "u_star", Permissions: []string{"*"}, Raw: map[string]any{"plan_tier": "free"}}
	r3 := httptest.NewRequest("GET", "/api/kb/usage", nil)
	r3 = r3.WithContext(withClaims(withUserID(r3.Context(), "u_star"), starClaims))
	if _, q := d.kbQuotaFor(r3); q != kbQuotaUnlimited {
		t.Fatalf("wildcard perm should be unlimited, got %+v", q)
	}

	// Self-host (auth disabled) → unlimited.
	dSelf := &Daemon{cfg: &config.Config{}}
	dSelf.cfg.Auth.Enabled = false
	r4 := httptest.NewRequest("GET", "/api/kb/usage", nil)
	if plan, q := dSelf.kbQuotaFor(r4); plan != "self-host" || q != kbQuotaUnlimited {
		t.Fatalf("self-host should be unlimited, got plan=%q quota=%+v", plan, q)
	}

	// A plan the configuration does not list gets the default plan.
	entClaims := &VerifierClaims{UserID: "u_ent", Raw: map[string]any{"plan_tier": "enterprise"}}
	r5 := httptest.NewRequest("GET", "/api/kb/usage", nil)
	r5 = r5.WithContext(withClaims(withUserID(r5.Context(), "u_ent"), entClaims))
	if plan, q := d.kbQuotaFor(r5); plan != "free" || q != kbQuotaOf(testQuotas().Plans["free"]) {
		t.Fatalf("an unlisted plan should get the default plan, got plan=%q quota=%+v", plan, q)
	}

	// No quota configured → unlimited, even with sign-in on.
	dOpen := &Daemon{cfg: &config.Config{}}
	dOpen.cfg.Auth.Enabled = true
	if plan, q := dOpen.kbQuotaFor(r); plan != "unlimited" || q != kbQuotaUnlimited {
		t.Fatalf("no quota configured should be unlimited, got plan=%q quota=%+v", plan, q)
	}
}

// kbWebsitePagesCap must return a real, KNOWN ceiling for every plan — never 0,
// which the JS-render crawl path reads as "silent default 100", quietly capping
// an unlimited (admin/self-host) crawl and reporting "0 pages".
func TestKBWebsitePagesCap(t *testing.T) {
	d := &Daemon{cfg: &config.Config{Quotas: testQuotas()}}
	d.cfg.Auth.Enabled = true

	free := &VerifierClaims{UserID: "u_f", Raw: map[string]any{"plan_tier": "free"}}
	r := httptest.NewRequest("GET", "/x", nil)
	r = r.WithContext(withClaims(withUserID(r.Context(), "u_f"), free))
	if got := d.kbWebsitePagesCap(r); got != 25 {
		t.Fatalf("free pages cap = %d, want 25", got)
	}

	admin := &VerifierClaims{UserID: "u_a", Roles: []string{"admin"}, Raw: map[string]any{"plan_tier": "free"}}
	ra := httptest.NewRequest("GET", "/x", nil)
	ra = ra.WithContext(withClaims(withUserID(ra.Context(), "u_a"), admin))
	if got := d.kbWebsitePagesCap(ra); got != 2000 {
		t.Fatalf("admin (unlimited) pages cap = %d, want 2000 (never 0)", got)
	}

	dSelf := &Daemon{cfg: &config.Config{}}
	dSelf.cfg.Auth.Enabled = false
	if got := dSelf.kbWebsitePagesCap(httptest.NewRequest("GET", "/x", nil)); got != 2000 {
		t.Fatalf("self-host pages cap = %d, want 2000 (never 0)", got)
	}
}
