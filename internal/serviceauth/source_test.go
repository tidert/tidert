package serviceauth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSource_AServiceKeyBecomesOneHourTokensRenewedOnce(t *testing.T) {
	var exchanges atomic.Int32
	down := atomic.Bool{}
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() || r.URL.Path != "/auth/keys/token" {
			w.WriteHeader(503)
			return
		}
		n := exchanges.Add(1)
		time.Sleep(20 * time.Millisecond)
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "svc-" + string(rune('0'+n)), "expires_in": 3600})
	}))
	defer auth.Close()

	t.Setenv("FLUXRT_SERVICE_KEY", "")
	t.Setenv("FLUXRT_BG_SERVICE_JWT", "static-jwt")
	if got := FromEnv(auth.URL, "FLUXRT_BG_SERVICE_JWT").Token(context.Background()); got != "static-jwt" {
		t.Fatalf("without a key the configured token is kept: %q", got)
	}

	t.Setenv("FLUXRT_SERVICE_KEY", "dk_service")
	s := FromEnv(auth.URL, "FLUXRT_BG_SERVICE_JWT")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if tok := s.Token(context.Background()); tok != "svc-1" {
				t.Errorf("every caller gets the exchanged token: %q", tok)
			}
		}()
	}
	wg.Wait()
	if n := exchanges.Load(); n != 1 {
		t.Fatalf("twenty callers at once exchange the key once: %d", n)
	}
	down.Store(true)
	s.exp = time.Now().Add(30 * time.Second)
	if tok := s.Token(context.Background()); tok != "svc-1" {
		t.Fatalf("while auth is down the last valid token is kept: %q", tok)
	}
}
