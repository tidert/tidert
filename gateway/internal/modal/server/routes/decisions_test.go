package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecide_RefusesMoreThanFourImagesBeforeAnyUpstreamCall(t *testing.T) {
	h := &DecisionsHandler{}
	body := `{"model":"clef-flash","state":"photos","questions":{"x":{"type":"noul","instructions":"x?"}},"images":["a","b","c","d","e"]}`
	rec := httptest.NewRecorder()
	h.Decide(rec, httptest.NewRequest(http.MethodPost, "/v1/decisions", strings.NewReader(body)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "too_many_images") {
		t.Fatalf("five images are refused with a clear code: %d %s", rec.Code, rec.Body.String())
	}
}

func TestDecide_RefusesImagesThatAreNotAList(t *testing.T) {
	h := &DecisionsHandler{}
	body := `{"model":"clef-flash","state":"photos","questions":{"x":{"type":"noul","instructions":"x?"}},"images":"a"}`
	rec := httptest.NewRecorder()
	h.Decide(rec, httptest.NewRequest(http.MethodPost, "/v1/decisions", strings.NewReader(body)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_images") {
		t.Fatalf("images must be a list: %d %s", rec.Code, rec.Body.String())
	}
}
