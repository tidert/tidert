package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// An answer awaited longer than the server's write timeout still arrives.
func TestAPIv1_AnAwaitedAnswerOutlivesTheWriteTimeout(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v1HoldOpen(w, 1)
		time.Sleep(400 * time.Millisecond)
		v1OK(w, http.StatusOK, map[string]any{"status": "completed"})
	}))
	srv.Config.WriteTimeout = 100 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)

	res, err := http.Get(srv.URL)
	if err != nil {
		t.Fatalf("the connection was cut while the answer was awaited: %v", err)
	}
	defer res.Body.Close()
	if body, err := io.ReadAll(res.Body); err != nil || res.StatusCode != http.StatusOK || len(body) == 0 {
		t.Fatalf("answer: %d %q %v", res.StatusCode, body, err)
	}
}
