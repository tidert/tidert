package publicapi

import (
	"context"
	"testing"
	"time"
)

func TestOriginChecker(t *testing.T) {
	s, ctx := newTestStore(t), context.Background()
	p := enabledProject(t, s, "user:a")
	origins := []string{"https://a_b.client.fr", "http://localhost:5173"}
	if _, err := s.UpdateProject(ctx, "user:a", p.ID, ProjectPatch{Origins: &origins}); err != nil {
		t.Fatal(err)
	}
	check := NewOriginChecker(s.db, 0)
	for origin, want := range map[string]bool{
		"https://a_b.client.fr": true,
		"http://localhost:5173": true,
		"https://axb.client.fr": false,
		"https://evil.example":  false,
		"not an origin":         false,
		"":                      false,
	} {
		if got := check(origin); got != want {
			t.Errorf("check(%q)=%v want %v", origin, got, want)
		}
	}
	off := false
	_, _ = s.UpdateProject(ctx, "user:a", p.ID, ProjectPatch{Enabled: &off})
	if check("https://a_b.client.fr") {
		t.Error("a disabled project's origin is still admitted")
	}

	cached := NewOriginChecker(s.db, time.Hour)
	on := true
	_, _ = s.UpdateProject(ctx, "user:a", p.ID, ProjectPatch{Enabled: &on})
	if !cached("http://localhost:5173") {
		t.Fatal("enabled origin refused")
	}
	_, _ = s.UpdateProject(ctx, "user:a", p.ID, ProjectPatch{Enabled: &off})
	if !cached("http://localhost:5173") {
		t.Error("cache should hold the verdict for its TTL")
	}
}
