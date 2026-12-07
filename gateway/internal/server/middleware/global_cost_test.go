package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fluxrt/fluxrt/gateway/internal/globalcost"
)

func TestEnforceGlobalCost_NilTrackerPassesThrough(t *testing.T) {
	called := false
	h := EnforceGlobalCost(nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(200)
	}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/", nil))
	if !called {
		t.Fatal("nil tracker must pass through")
	}
}

func TestEnforceGlobalCost_BelowCapPasses(t *testing.T) {
	tr := globalcost.New(100, globalcost.PeriodMonthly, nil)
	tr.Record(40)
	h := EnforceGlobalCost(tr)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/", nil))
	if w.Code != 200 {
		t.Fatalf("below-cap must pass, got %d", w.Code)
	}
}

func TestEnforceGlobalCost_AtCapReturns402WithStructuredBody(t *testing.T) {
	tr := globalcost.New(100, globalcost.PeriodMonthly, nil)
	tr.Record(150)
	h := EnforceGlobalCost(tr)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("handler must NOT be called when over cap")
	}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/", nil))
	if w.Code != http.StatusPaymentRequired {
		t.Fatalf("expected 402, got %d", w.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("body must be JSON: %v", err)
	}
	detail, ok := body["detail"].(map[string]any)
	if !ok {
		t.Fatalf("body must have detail object, got %v", body)
	}
	if detail["code"] != "global_cap_reached" {
		t.Fatalf("detail.code wrong: %v", detail["code"])
	}
	if detail["category"] != "billing" {
		t.Fatalf("detail.category wrong: %v", detail["category"])
	}
}
