package identity

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func newStore(t *testing.T) (*Store, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.AgentIdentity{}, &models.TeamMember{}); err != nil {
		t.Fatal(err)
	}
	return New(db), db
}

func TestNormalizeHandle(t *testing.T) {
	for in, want := range map[string]string{
		"Léa":             "lea",
		"@Léa":            "lea",
		"Marc Diallo":     "marc-diallo",
		"  Chloé_Dupont ": "chloe-dupont",
		"Ça--va!!":        "ca-va",
		"Ñandú 2":         "nandu-2",
		"---":             "",
		"fluxrt-code":     "fluxrt-code",
	} {
		if got := NormalizeHandle(in); got != want {
			t.Errorf("NormalizeHandle(%q) = %q, want %q", in, got, want)
		}
	}
	long := NormalizeHandle("a very long name that keeps going on and on")
	if len(long) > maxHandleLen || long[len(long)-1] == '-' {
		t.Errorf("long handles are capped cleanly, got %q", long)
	}
	for _, h := range []string{"all", "tous", "Léa", ""} {
		if ValidHandle(h) {
			t.Errorf("%q must not be a valid stored handle", h)
		}
	}
}

func TestCreate_HandleIsUniquePerWorkspaceEvenOnceArchived(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	lea, err := s.Create(ctx, "alice", UserScope("alice"), Input{Handle: "Léa", Name: "Léa Martin", AppID: "fluxrt-code"})
	if err != nil {
		t.Fatal(err)
	}
	if lea.Handle != "lea" || lea.Name != "Léa Martin" {
		t.Fatalf("handle normalized, name kept as written: %+v", lea)
	}
	if _, err := s.Create(ctx, "alice", UserScope("alice"), Input{Handle: "lea", Name: "Another", AppID: "chat"}); !errors.Is(err, ErrHandleTaken) {
		t.Fatalf("a second @lea in the same workspace must be refused, got %v", err)
	}
	if _, err := s.SetArchived(ctx, "alice", lea.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, "alice", UserScope("alice"), Input{Handle: "lea", Name: "Reuse", AppID: "chat"}); !errors.Is(err, ErrHandleTaken) {
		t.Fatalf("an archived handle stays reserved, got %v", err)
	}
	if _, err := s.Create(ctx, "bob", UserScope("bob"), Input{Handle: "lea", Name: "Bob's Léa", AppID: "chat"}); err != nil {
		t.Fatalf("another workspace can use the same handle: %v", err)
	}
	if _, err := s.Create(ctx, "alice", UserScope("bob"), Input{Handle: "x", Name: "X", AppID: "chat"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("creating in someone else's workspace is forbidden, got %v", err)
	}
	for _, in := range []Input{{Handle: "all", Name: "A", AppID: "chat"}, {Handle: "lea2", Name: " ", AppID: "chat"}, {Handle: "z", Name: "Z"}} {
		if _, err := s.Create(ctx, "alice", UserScope("alice"), in); !errors.Is(err, ErrBadInput) {
			t.Fatalf("invalid input %+v must be refused, got %v", in, err)
		}
	}
}

func TestResolveAndListStayInsideTheCallersWorkspaces(t *testing.T) {
	s, db := newStore(t)
	ctx := context.Background()
	if err := db.Create(&models.TeamMember{TeamID: "acme", UserID: "alice", Status: "active"}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, "alice", UserScope("alice"), Input{Handle: "lea", Name: "Léa", AppID: "fluxrt-code"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, "alice", TeamScope("acme"), Input{Handle: "marc", Name: "Marc", AppID: "fluxrt-code"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, "bob", UserScope("bob"), Input{Handle: "sofia", Name: "Sofia", AppID: "fluxrt-sites"}); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"@Léa", "marc"} {
		if _, err := s.Resolve(ctx, "alice", h); err != nil {
			t.Fatalf("alice resolves %s: %v", h, err)
		}
	}
	if _, err := s.Resolve(ctx, "alice", "sofia"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another user's identity must not resolve, got %v", err)
	}
	rows, err := s.List(ctx, "alice", false)
	if err != nil || len(rows) != 2 {
		t.Fatalf("alice lists her own and her team's identities only, got %d %v", len(rows), err)
	}
	if _, err := s.Get(ctx, "bob", rows[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an identity outside the caller's workspaces reads as not found, got %v", err)
	}
}

func TestArchiveHidesButNeverDeletes(t *testing.T) {
	s, db := newStore(t)
	ctx := context.Background()
	lea, _ := s.Create(ctx, "alice", UserScope("alice"), Input{Handle: "lea", Name: "Léa", AppID: "fluxrt-code"})
	if _, err := s.SetArchived(ctx, "alice", lea.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Resolve(ctx, "alice", "lea"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an archived identity no longer routes, got %v", err)
	}
	if rows, _ := s.List(ctx, "alice", false); len(rows) != 0 {
		t.Fatalf("an archived identity is hidden from the list")
	}
	var n int64
	db.Model(&models.AgentIdentity{}).Where("id = ?", lea.ID).Count(&n)
	if n != 1 {
		t.Fatal("archiving must keep the row")
	}
	back, err := s.SetArchived(ctx, "alice", lea.ID, false)
	if err != nil || back.ArchivedAt != nil {
		t.Fatalf("unarchive restores it: %+v %v", back, err)
	}
	if _, err := s.Resolve(ctx, "alice", "lea"); err != nil {
		t.Fatalf("an unarchived identity routes again: %v", err)
	}
}

func TestUpdateKeepsTheHandle(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	lea, _ := s.Create(ctx, "alice", UserScope("alice"), Input{Handle: "lea", Name: "Léa", AppID: "fluxrt-code"})
	name, title, blank := "Léa Martin", "Tech lead", "  "
	got, err := s.Update(ctx, "alice", lea.ID, Patch{Name: &name, Title: &title})
	if err != nil || got.Name != "Léa Martin" || got.Title != "Tech lead" || got.Handle != "lea" {
		t.Fatalf("update edits the profile, never the handle: %+v %v", got, err)
	}
	if _, err := s.Update(ctx, "alice", lea.ID, Patch{Name: &blank}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("an empty name is refused, got %v", err)
	}
}

func TestEnsureDefaults_OneIdentityPerAppIdempotentWithFreeHandles(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	if _, err := s.Create(ctx, "alice", UserScope("alice"), Input{Handle: "code", Name: "Someone", AppID: "chat"}); err != nil {
		t.Fatal(err)
	}
	apps := []AppDefault{
		{AppID: "fluxrt-code", AppName: "Code", Name: "FluxRT Code", Handle: "code", Title: "Developer"},
		{AppID: "fluxrt-docx", AppName: "Docx"},
		{AppID: "chat", AppName: "Chat", Name: "Chat", Handle: "all"},
	}
	for i := 0; i < 2; i++ {
		if err := s.EnsureDefaults(ctx, "alice", apps); err != nil {
			t.Fatal(err)
		}
	}
	rows, _ := s.List(ctx, "alice", false)
	byApp := map[string][]models.AgentIdentity{}
	for _, r := range rows {
		if r.IsDefault {
			byApp[r.AppID] = append(byApp[r.AppID], r)
		}
	}
	if len(byApp) != 3 || len(byApp["fluxrt-code"]) != 1 || len(byApp["chat"]) != 1 {
		t.Fatalf("exactly one default identity per app, even when run twice: %v", byApp)
	}
	if h := byApp["fluxrt-code"][0].Handle; h != "code-2" {
		t.Fatalf("a taken suggested handle gets a free variant, got %q", h)
	}
	if h := byApp["chat"][0].Handle; h != "chat" {
		t.Fatalf("a reserved suggestion falls back to the name, got %q", h)
	}
	if byApp["fluxrt-code"][0].Title != "Developer" {
		t.Fatal("the YAML identity's title is kept")
	}
	docx := byApp["fluxrt-docx"][0]
	if docx.Name == "Docx" || len(strings.Fields(docx.Name)) != 1 || len(docx.Name) > 5 || docx.Handle != NormalizeHandle(docx.Name) {
		t.Fatalf("an app without a YAML identity gets a short one-word name that is also its handle, got %q @%s", docx.Name, docx.Handle)
	}
	if want := "dicebear:avataaars-" + profileOf(docx.Name) + ":" + docx.Handle; profileOf(docx.Name) == "" || docx.Avatar != want {
		t.Fatalf("the face matches the name's profile, got %q want %q", docx.Avatar, want)
	}
	if byApp["fluxrt-code"][0].Avatar != "" {
		t.Fatal("a YAML identity keeps its own avatar choice")
	}
}

func TestEnsureDefaults_FillsTheFaceOfAlreadyNamedDefaultsOnlyWhenEmpty(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	named, _ := s.Create(ctx, "alice", UserScope("alice"), Input{Handle: "omar", Name: "Omar", AppID: "fluxrt-code", IsDefault: true})
	chosen, _ := s.Create(ctx, "alice", UserScope("alice"), Input{Handle: "hana", Name: "Hana Kim", Avatar: "dicebear:avataaars:g1-3", AppID: "fluxrt-docx", IsDefault: true})
	if err := s.EnsureDefaults(ctx, "alice", []AppDefault{{AppID: "fluxrt-code", AppName: "Code"}, {AppID: "fluxrt-docx", AppName: "Docx"}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx, "alice", named.ID); got.Avatar != "dicebear:avataaars-m:omar" || got.Name != "Omar" {
		t.Fatalf("an empty face is filled from the name's profile, got %q %q", got.Name, got.Avatar)
	}
	if got, _ := s.Get(ctx, "alice", chosen.ID); got.Avatar != "dicebear:avataaars:g1-3" || got.Name != "Hana Kim" {
		t.Fatalf("an identity whose face the user picked is never renamed or restyled, got %q %q", got.Name, got.Avatar)
	}
}

func TestEnsureDefaults_ShortensUntouchedLegacyFullNames(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	old, _ := s.Create(ctx, "alice", UserScope("alice"), Input{Handle: "yuki", Name: "Yuki Tanaka", Avatar: "dicebear:avataaars-f:yuki", AppID: "fluxrt-code", IsDefault: true})
	if err := s.EnsureDefaults(ctx, "alice", []AppDefault{{AppID: "fluxrt-code", AppName: "Code"}}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(ctx, "alice", old.ID)
	if len(strings.Fields(got.Name)) != 1 || got.Handle != NormalizeHandle(got.Name) || got.Avatar != personaAvatar(got.Name, got.Handle) {
		t.Fatalf("an untouched two-word default becomes a short name with a matching face, got %q @%s %q", got.Name, got.Handle, got.Avatar)
	}
}

func TestEnsureDefaults_GivesRealNamesToUntouchedAppNamedDefaults(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	old, err := s.Create(ctx, "alice", UserScope("alice"), Input{Handle: "code", Name: "Code", AppID: "fluxrt-code", IsDefault: true})
	if err != nil {
		t.Fatal(err)
	}
	edited, err := s.Create(ctx, "alice", UserScope("alice"), Input{Handle: "docx", Name: "Docx", Title: "Writer", AppID: "fluxrt-docx", IsDefault: true})
	if err != nil {
		t.Fatal(err)
	}
	apps := []AppDefault{{AppID: "fluxrt-code", AppName: "Code"}, {AppID: "fluxrt-docx", AppName: "Docx"}, {AppID: "fluxrt-sheets", AppName: "Sheets"}}
	if err := s.EnsureDefaults(ctx, "alice", apps); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(ctx, "alice", old.ID)
	if got.Name == "Code" || got.Handle == "code" {
		t.Fatalf("an untouched default named after its app gets a real name, got %q @%s", got.Name, got.Handle)
	}
	kept, _ := s.Get(ctx, "alice", edited.ID)
	if kept.Name != "Docx" || kept.Handle != "docx" {
		t.Fatalf("a default the user edited is left alone, got %q @%s", kept.Name, kept.Handle)
	}
	rows, _ := s.List(ctx, "alice", false)
	seen := map[string]bool{}
	for _, r := range rows {
		if seen[r.Name] {
			t.Fatalf("two agents got the same name %q", r.Name)
		}
		seen[r.Name] = true
	}
	if err := s.EnsureDefaults(ctx, "alice", apps); err != nil {
		t.Fatal(err)
	}
	again, _ := s.Get(ctx, "alice", old.ID)
	if again.Name != got.Name || again.Handle != got.Handle {
		t.Fatalf("a given name is stable across calls: %q → %q", got.Name, again.Name)
	}
}

func TestEnsureDefaults_TheAppsDeclaredFaceWinsOverTheAutomaticOne(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	apps := []AppDefault{{AppID: "fluxrt-code", AppName: "Code"}}
	if err := s.EnsureDefaults(ctx, "alice", apps); err != nil {
		t.Fatal(err)
	}
	rows, _ := s.List(ctx, "alice", false)
	if len(rows) != 1 || rows[0].Avatar != personaAvatar(rows[0].Name, rows[0].Handle) {
		t.Fatalf("without a declared face the name's profile is used, got %+v", rows)
	}
	apps[0].Avatar = "dicebear:avataaars-f:studio-pick"
	if err := s.EnsureDefaults(ctx, "alice", apps); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(ctx, "alice", rows[0].ID)
	if got.Avatar != "dicebear:avataaars-f:studio-pick" {
		t.Fatalf("a face declared by the app replaces the automatic one, got %q", got.Avatar)
	}
	mine := "dicebear:avataaars:g2-5"
	if _, err := s.Update(ctx, "alice", got.ID, Patch{Avatar: &mine}); err != nil {
		t.Fatal(err)
	}
	apps[0].Avatar = "dicebear:avataaars-m:other"
	if err := s.EnsureDefaults(ctx, "alice", apps); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.Get(ctx, "alice", got.ID); got.Avatar != mine {
		t.Fatalf("a face the user picked is never overridden by the app, got %q", got.Avatar)
	}
}
