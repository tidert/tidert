package server

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/fluxrt/fluxrt/runtime/internal/application/publicapi"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func TestPublishedSocket_EndUserTokenOpensTheRealtimeChannel(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	_ = db.AutoMigrate(&models.PublicProject{}, &models.PublicProjectKey{}, &models.PublicEndUser{}, &models.PublicEndUserSession{}, &models.PublicUsage{})
	d := &Daemon{gdb: db, cfg: &config.Config{PublicAPI: config.PublicAPI{Enabled: true}}}
	ctx := context.Background()
	st := publicapi.New(db)
	p, _ := st.CreateProject(ctx, "user:creator", "creator", "P")
	on, agents := true, []string{"app-1"}
	p, _ = st.UpdateProject(ctx, "user:creator", p.ID, publicapi.ProjectPatch{Enabled: &on, Agents: &agents})
	u, _ := st.EnsureEndUser(ctx, p.ID, "cust-1", publicapi.UserToken, "")
	mint := func(exp time.Time) string {
		return publicapi.MintEndUserToken(d.endUserTokenKey(), publicapi.EndUserClaims{ProjectID: p.ID, EndUserID: u.ID, Exp: exp.Unix()})
	}

	v := &JWTAuthValidator{EndUser: d.exchangeCredential}
	id, err := v.Validate(ctx, mint(time.Now().Add(time.Hour)), map[string]any{})
	if err != nil || id.UserID != "eu_"+u.ID {
		t.Fatalf("end user socket: id=%+v err=%v", id, err)
	}
	if e, ok := embedUserByID(id.UserID); !ok || !e.allows("app-1") || e.allows("app-2") {
		t.Fatal("the socket identity must carry the project's agent scope")
	}

	for name, tok := range map[string]string{
		"expired": mint(time.Now().Add(-time.Minute)),
		"forged":  mint(time.Now().Add(time.Hour)) + "x",
		"garbage": "eut_nope",
	} {
		if _, err := v.Validate(ctx, tok, map[string]any{}); err == nil {
			t.Errorf("%s end-user token accepted on the socket", name)
		}
	}

	off := &JWTAuthValidator{}
	if _, err := off.Validate(ctx, mint(time.Now().Add(time.Hour)), map[string]any{}); err == nil {
		t.Error("public API off: an end-user token must not open the socket")
	}
}
