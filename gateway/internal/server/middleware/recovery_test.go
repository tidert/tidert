package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A handler gives up on an answer it has begun with http.ErrAbortHandler: a
// reverse proxy does it when the provider breaks off. The caller has to see a
// broken answer, not a shorter one that looks whole with an error text at its end.
func TestRecovery_AnAnswerCutShortIsNotPassedOffAsWhole(t *testing.T) {
	srv := httptest.NewServer(Recovery(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "half an image")
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	})))
	defer srv.Close()

	res, err := http.Get(srv.URL)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err == nil {
		t.Errorf("the cut answer read as a whole one: %q", body)
	}
	if strings.Contains(string(body), "internal_error") {
		t.Errorf("an error text was added to the answer: %q", body)
	}
}

func TestRecovery_AnUnexpectedPanicStillAnswers500(t *testing.T) {
	rec := httptest.NewRecorder()
	Recovery(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") })).
		ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "internal_error") {
		t.Errorf("got %d %q, want a 500 internal_error", rec.Code, rec.Body.String())
	}
}
