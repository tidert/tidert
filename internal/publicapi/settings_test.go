package publicapi

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestSettings_ConnectorsPolicy(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	p := enabledProject(t, s, "user:a")
	if got := SettingsOf(p).Connectors; got != ConnectorsVisitor {
		t.Fatalf("a new project must never hand the creator's accounts to its visitors, got %q", got)
	}

	raw := json.RawMessage(`{"guests":true,"connectors":"owner"}`)
	p, err := s.UpdateProject(ctx, "user:a", p.ID, ProjectPatch{Settings: &raw})
	if err != nil {
		t.Fatal(err)
	}
	if st := SettingsOf(p); st.Connectors != ConnectorsOwner || !st.Guests {
		t.Fatalf("the creator's accounts, once chosen, must be kept with the other rules: %+v", st)
	}
	raw = json.RawMessage(`{"guests":true,"connectors":"visitor"}`)
	if p, err = s.UpdateProject(ctx, "user:a", p.ID, ProjectPatch{Settings: &raw}); err != nil {
		t.Fatal(err)
	}

	bad := json.RawMessage(`{"connectors":"everyone"}`)
	if _, err := s.UpdateProject(ctx, "user:a", p.ID, ProjectPatch{Settings: &bad}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("an unknown policy must be refused, got %v", err)
	}
	if got := SettingsOf(p).Connectors; got != ConnectorsVisitor {
		t.Fatalf("a refused update changes nothing, got %q", got)
	}
}
