package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/runtime/context/injection"
)

func TestAPIv1_FocusSkillsAreCheckedLikeToolNames(t *testing.T) {
	ok := httptest.NewRecorder()
	if !v1Focus(ok, httptest.NewRequest(http.MethodPost, "/", nil), &injection.FocusRequest{Skills: []string{"prospect-list-builder", "/campaign-planning"}}) {
		t.Fatalf("valid skill names refused: %d %s", ok.Code, ok.Body.String())
	}
	blank := httptest.NewRecorder()
	if v1Focus(blank, httptest.NewRequest(http.MethodPost, "/", nil), &injection.FocusRequest{Skills: []string{" "}}) || blank.Code != http.StatusUnprocessableEntity || !strings.Contains(blank.Body.String(), "focus.skills") {
		t.Fatalf("a blank skill name was accepted (%d %s)", blank.Code, blank.Body.String())
	}
}
