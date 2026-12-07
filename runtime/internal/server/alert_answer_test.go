package server

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

func TestAlertAnswer_TheOwnersAnswerIsKeptForEveryCustomer(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.OwnerAlert{}, &models.CompanyProfile{}); err != nil {
		t.Fatal(err)
	}
	d.gdb.Create(&models.OwnerAlert{ID: "a1", UserID: "alice", Kind: alertCustomerAsks, Params: `{"message":"Un client demande à quelle heure le cabinet ouvre demain."}`, CreatedAt: time.Now().UTC()})
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Post("/api/owner/alerts/{id}/answer", d.answerOwnerAlert)
	})
	code, out := h.do(t, http.MethodPost, "/api/owner/alerts/a1/answer", "alice", map[string]any{"text": "Tous les jours de 8 h à 20 h.", "save": true})
	if code != 200 || out["saved"] != true {
		t.Fatalf("the answer is saved: %d %v", code, out)
	}
	faq := d.companyAnswer(t.Context(), "alice", "owner_faq")
	if !strings.Contains(faq, "à quelle heure le cabinet ouvre") || !strings.Contains(faq, "8 h à 20 h") {
		t.Fatalf("the question and its answer join what the agent knows: %q", faq)
	}
	if !strings.Contains(workBrief(`{"owner_faq":{"label":"Answers the owner already gave","value":`+strconv.Quote(faq)+`}}`, "", "", ""), "8 h à 20 h") {
		t.Fatal("the agent reads it in her brief")
	}
	var a models.OwnerAlert
	d.gdb.First(&a, "id = ?", "a1")
	if a.DoneAt == nil {
		t.Fatal("the alert is handled")
	}
}
