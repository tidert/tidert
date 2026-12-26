package routes

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthz_NamesItsInstanceOnlyWhenOneIsSet(t *testing.T) {
	w := httptest.NewRecorder()
	HealthzOf("inst-1")(w, httptest.NewRequest("GET", "/healthz", nil))
	if !strings.Contains(w.Body.String(), `"instance":"inst-1"`) {
		t.Fatal(w.Body.String())
	}
	w = httptest.NewRecorder()
	Healthz(w, httptest.NewRequest("GET", "/healthz", nil))
	if strings.Contains(w.Body.String(), "instance") {
		t.Fatal(w.Body.String())
	}
}
