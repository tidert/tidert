package identity

import (
	"context"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func autoDefault(t *testing.T, s *Store, handle, name, app string) *models.AgentIdentity {
	t.Helper()
	row, err := s.Create(context.Background(), "u1", UserScope("u1"), Input{Handle: handle, Name: name, AppID: app, IsDefault: true, Avatar: personaAvatar(name, handle)})
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func TestAdopt_ThePackAgentBecomesTheAppsOnlyVisibleAgent(t *testing.T) {
	s, db := newStore(t)
	ctx := context.Background()
	finance := autoDefault(t, s, "hugo", "Hugo", "fluxrt-finance")
	tim := autoDefault(t, s, "tim", "Tim", "fluxrt-marketing")
	got, err := s.AdoptForTemplate(ctx, "u1", UserScope("u1"), Input{Handle: "hugo", Name: "Hugo", Title: "Responsable marketing", AppID: "fluxrt-marketing"})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != tim.ID || got.Handle != "hugo" || got.Title != "Responsable marketing" || !got.IsDefault {
		t.Fatalf("the untouched marketing agent becomes the pack's Hugo instead of a second marketing agent: %+v", got)
	}
	var n int64
	db.Model(&models.AgentIdentity{}).Where("app_id = ?", "fluxrt-marketing").Count(&n)
	if n != 1 {
		t.Fatalf("one agent per job, got %d for marketing", n)
	}
	var fin models.AgentIdentity
	db.Where("id = ?", finance.ID).First(&fin)
	if fin.Handle == "hugo" || fin.Name == "Hugo" {
		t.Fatalf("the finance agent that held the name gets another one: %+v", fin)
	}
}

func TestAdopt_AnAgentTheUserCustomisedIsNeverTaken(t *testing.T) {
	s, db := newStore(t)
	ctx := context.Background()
	mine, err := s.Create(ctx, "u1", UserScope("u1"), Input{Handle: "lea", Name: "Léa", Title: "Ma com", AppID: "fluxrt-marketing", IsDefault: true})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.AdoptForTemplate(ctx, "u1", UserScope("u1"), Input{Handle: "hugo", Name: "Hugo", AppID: "fluxrt-marketing"})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID == mine.ID {
		t.Fatal("a customised agent keeps its identity")
	}
	var back models.AgentIdentity
	db.Where("id = ?", mine.ID).First(&back)
	if back.Name != "Léa" || back.Title != "Ma com" {
		t.Fatalf("the user's agent is untouched: %+v", back)
	}
}
