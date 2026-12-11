package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func TestVisitorSessionRequest_KeepsOnlyWhatAVisitorMayChoose(t *testing.T) {
	in := createSessionRequest{
		Title: "t", Message: "m", ClientMessageID: "c", Mode: "plan", Skill: "s", Template: "tp",
		ClientContext: map[string]any{"page": "/"}, Attachments: []sessionstore.BlobRef{{}}, Quotes: []quoteRef{{}},
		Identity: "@boss", Workspace: "w", Workdir: "/etc", ThreadOf: "other", ContinueHandle: "h",
		WorkspaceAppID: "studio-builder", SessionID: "taken", EntryAgent: "admin", Context: "x",
		Model: "expensive", TriggerEvent: map[string]any{"cron": true},
	}
	out := visitorSessionRequest(in)
	if out.Identity != "" || out.Workspace != "" || out.Workdir != "" || out.ThreadOf != "" || out.ContinueHandle != "" ||
		out.WorkspaceAppID != "" || out.SessionID != "" || out.EntryAgent != "" || out.Context != "" || out.Model != "" || out.TriggerEvent != nil {
		t.Fatalf("a visitor kept a creator's field: %+v", out)
	}
	if out.Title != "t" || out.Message != "m" || out.ClientMessageID != "c" || out.Mode != "plan" || out.Skill != "s" ||
		out.Template != "tp" || out.ClientContext == nil || len(out.Attachments) != 1 || len(out.Quotes) != 1 {
		t.Fatalf("a visitor lost a field of their own: %+v", out)
	}
}

// Opening a conversation with its first message used to skip the person's plan:
// one new conversation per question went past any limit.
func TestCreateSession_TheFirstMessageCountsAgainstThePlan(t *testing.T) {
	x := newDeskHarness(t)
	if err := x.d.gdb.AutoMigrate(&models.PublicPlan{}, &models.PublicUsage{}); err != nil {
		t.Fatal(err)
	}
	id, sk, _ := x.project(t, `{"enabled":true}`)
	x.d.gdb.Model(&models.PublicProject{}).Where("id = ?", id).Update("agents", `["support"]`)
	owner := map[string]string{"X-User-ID": "user-a"}
	if code, b := x.call(t, "PUT", "/api/published-projects/"+id+"/plans/free", owner, `{"name":"Free","limits":[{"counter":"messages","amount":0,"period":"day"}]}`); code != http.StatusOK {
		t.Fatalf("plan: %d %s", code, b)
	}
	_, body := x.call(t, "POST", "/api/public/projects/token", map[string]string{"Authorization": "Bearer " + sk}, `{"user_id":"cust-1"}`)
	var tok struct {
		EndUserID string `json:"end_user_id"`
	}
	_ = json.Unmarshal([]byte(body), &tok)

	claims := &VerifierClaims{UserID: embedUserPrefix + tok.EndUserID, Raw: map[string]any{
		"token_use": "embed_user", "owner": "user-a", "project": id, "apps": []any{"support"},
	}}
	req := httptest.NewRequest(http.MethodPost, "/api/apps/support/sessions", strings.NewReader(`{"message":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	rc := chi.NewRouteContext()
	rc.URLParams.Add("app_id", "support")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rc)
	ctx = withClaims(withUserID(ctx, claims.UserID), claims)
	rec := httptest.NewRecorder()
	x.d.createSession(rec, req.WithContext(ctx))
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "quota_reached") {
		t.Fatalf("a first message went past the plan: %d %s", rec.Code, rec.Body.String())
	}
}
