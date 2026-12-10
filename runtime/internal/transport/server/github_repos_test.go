package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/transport/server/mcpoauth"
)

func TestGithubRepos_AnExpiredTokenAsksToReconnect(t *testing.T) {
	h := sarahHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.Credential{}); err != nil {
		t.Fatal(err)
	}
	sealer, err := mcpoauth.NewSealer(filepath.Join(t.TempDir(), "key"))
	if err != nil {
		t.Fatal(err)
	}
	d.mcpOAuth = mcpoauth.NewService(d.gdb, sealer)
	if err := d.mcpOAuth.SetManual(context.Background(), "gus", githubProviderKey, &mcpoauth.Token{AccessToken: "expired"}); err != nil {
		t.Fatal(err)
	}
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
	}))
	defer gh.Close()
	old := githubAPIBase
	githubAPIBase = gh.URL
	defer func() { githubAPIBase = old }()
	t.Setenv("FLUXRT_CONNECTORS_SECRET", "")

	rec := httptest.NewRecorder()
	d.githubRepos(rec, httptest.NewRequest(http.MethodGet, "/api/github/repos", nil).WithContext(withUserID(context.Background(), "gus")))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "github_not_connected") {
		t.Fatalf("an expired GitHub token gets the reconnect answer, not a server error: %d %s", rec.Code, rec.Body.String())
	}
}
