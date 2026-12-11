package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func TestPublishedPlans_TheCreatorsPlansStopAPersonAtTheirLimit(t *testing.T) {
	x := newDeskHarness(t)
	if err := x.d.gdb.AutoMigrate(&models.PublicPlan{}, &models.PublicUsage{}); err != nil {
		t.Fatal(err)
	}
	id, sk, _ := x.project(t, `{"enabled":true}`)
	x.d.gdb.Model(&models.PublicProject{}).Where("id = ?", id).Update("agents", `["support"]`)
	owner := map[string]string{"X-User-ID": "user-a"}
	base := "/api/published-projects/" + id

	if code, b := x.call(t, "PUT", base+"/plans/free", owner, `{"name":"Découverte","limits":[{"counter":"messages","amount":2,"period":"day"}]}`); code != http.StatusOK {
		t.Fatalf("free plan: %d %s", code, b)
	}
	if code, b := x.call(t, "PUT", base+"/plans/pro", owner, `{"name":"Pro","features":{"export_pdf":true}}`); code != http.StatusOK {
		t.Fatalf("pro plan: %d %s", code, b)
	}
	if code, _ := x.call(t, "PUT", base+"/plans/x", map[string]string{"X-User-ID": "user-b"}, `{"name":"X"}`); code != http.StatusNotFound {
		t.Errorf("another account changed the plans: %d", code)
	}
	if code, _ := x.call(t, "PUT", base+"/plans/bad", owner, `{"name":"Bad","limits":[{"counter":"messages","amount":5,"period":"hour"}]}`); code != http.StatusBadRequest {
		t.Errorf("an invalid period was accepted: %d", code)
	}
	if code, _ := x.call(t, "DELETE", base+"/plans/free", owner, ""); code != http.StatusConflict {
		t.Errorf("the default plan was deleted: %d", code)
	}

	auth := map[string]string{"Authorization": "Bearer " + sk}
	_, body := x.call(t, "POST", "/api/public/projects/token", auth, `{"user_id":"cust-1"}`)
	var tok struct {
		Token     string `json:"token"`
		EndUserID string `json:"end_user_id"`
	}
	_ = json.Unmarshal([]byte(body), &tok)
	e := &embedUser{User: "eu_" + tok.EndUserID, Owner: "user-a", Project: id, Apps: []string{"support"}}
	ctx := context.Background()
	if x.d.messageQuota(ctx, e) != nil || x.d.messageQuota(ctx, e) != nil {
		t.Fatal("the first two messages are refused")
	}
	b := x.d.messageQuota(ctx, e)
	if b == nil || b.Scope != "user" || b.Plan != "free" || b.ResetsAt.IsZero() {
		t.Fatalf("third message: %+v", b)
	}

	me := map[string]string{"Authorization": "Bearer " + tok.Token}
	code, body := x.call(t, "GET", "/api/public/projects/me/plan", me, "")
	if code != http.StatusOK || !strings.Contains(body, `"plan":"free"`) || !strings.Contains(body, `"used":2`) {
		t.Fatalf("my plan: %d %s", code, body)
	}
	if code, _ := x.call(t, "GET", "/api/public/projects/me/plan", map[string]string{"Authorization": "Bearer " + sk}, ""); code != http.StatusUnauthorized {
		t.Errorf("a project key read a person's plan: %d", code)
	}

	if code, b := x.call(t, "PUT", base+"/users/"+tok.EndUserID+"/plan", owner, `{"plan":"pro"}`); code != http.StatusOK || !strings.Contains(b, `"export_pdf":true`) {
		t.Fatalf("move to pro: %d %s", code, b)
	}
	if x.d.messageQuota(ctx, e) != nil {
		t.Fatal("pro is still blocked")
	}
	if code, _ := x.call(t, "PUT", base+"/users/"+tok.EndUserID+"/plan", owner, `{"plan":"gold"}`); code != http.StatusNotFound {
		t.Errorf("an unknown plan was set: %d", code)
	}
	_, body = x.call(t, "GET", base+"/users", owner, "")
	if !strings.Contains(body, `"plan":"pro"`) {
		t.Errorf("users list does not show the plan: %s", body)
	}

	// The project ceiling stops everyone, whatever their plan.
	if code, b := x.call(t, "PATCH", base, owner, `{"settings":{"quota":{"timezone":"Etc/UTC","project_limits":[{"counter":"messages","amount":4,"period":"day"}]}}}`); code != http.StatusOK {
		t.Fatalf("project ceiling: %d %s", code, b)
	}
	if b := x.d.messageQuota(ctx, e); b != nil {
		t.Fatalf("the 4th message of the project is refused: %+v", b)
	}
	if b := x.d.messageQuota(ctx, e); b == nil || b.Scope != "project" {
		t.Fatalf("the project ceiling did not stop a pro: %+v", b)
	}
}
