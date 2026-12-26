package routes

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidert/tidert/gateway/internal/accounts"
	"github.com/tidert/tidert/gateway/internal/db/dbtest"
)

func databaseHandler(t *testing.T, file string) (*SetupHandler, *atomic.Int32, *accounts.Store) {
	t.Helper()
	pool, _ := dbtest.Open(t)
	store := accounts.New(pool)
	var restarts atomic.Int32
	h := &SetupHandler{
		Accounts:       store,
		RequireAdmin:   func(http.ResponseWriter, *http.Request) bool { return true },
		DatabaseDriver: "sqlite",
		DatabaseFile:   file,
		RequestRestart: func() { restarts.Add(1) },
		PingPostgres: func(_ context.Context, dsn string) error {
			if strings.Contains(dsn, "good-host") {
				return nil
			}
			return errors.New("dial tcp: connection refused password=secret")
		},
	}
	return h, &restarts, store
}

func choose(h *SetupHandler, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/admin/setup/database", bytes.NewBufferString(body))
	r.Header.Set("Content-Type", "application/json")
	h.ChooseDatabase(w, r)
	return w
}

func TestChooseDatabase_PostgresIsSavedPrivatelyAndTheGatewayRestarts(t *testing.T) {
	file := filepath.Join(t.TempDir(), "secrets", "gateway-database-url")
	h, restarts, _ := databaseHandler(t, file)

	w := choose(h, `{"driver":"postgres","url":"postgres://tide:pw@bad-host:5432/tide"}`)
	if w.Code != 422 || strings.Contains(w.Body.String(), "pw") || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("unreachable: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("an address Postgres refused was saved")
	}
	if w := choose(h, `{"driver":"postgres","url":"mysql://x@good-host/db"}`); w.Code != 422 {
		t.Fatalf("another scheme: %d", w.Code)
	}

	w = choose(h, `{"driver":"postgres","url":"postgres://tide:pw@good-host:5432/tide"}`)
	if w.Code != 202 || strings.Contains(w.Body.String(), "pw@") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	raw, err := os.ReadFile(file)
	if err != nil || string(raw) != "postgres://tide:pw@good-host:5432/tide" {
		t.Fatalf("%q %v", raw, err)
	}
	st, _ := os.Stat(file)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", st.Mode().Perm())
	}
	deadline := time.Now().Add(2 * time.Second)
	for restarts.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if restarts.Load() != 1 {
		t.Fatal("the gateway was not asked to restart")
	}

	h.DatabaseDriver = "postgres"
	if w := choose(h, `{"driver":"sqlite"}`); w.Code != 202 {
		t.Fatalf("back to sqlite: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("going back to SQLite kept the Postgres address")
	}
}

func TestChooseDatabase_OnlyUnderTideDevAndBeforeTheSetupEnds(t *testing.T) {
	h, _, store := databaseHandler(t, "")
	if w := choose(h, `{"driver":"sqlite"}`); w.Code != 409 || !strings.Contains(w.Body.String(), "database_fixed") {
		t.Fatalf("a gateway started without tide dev: %d %s", w.Code, w.Body)
	}
	h.DatabaseFile = filepath.Join(t.TempDir(), "db-url")
	if err := store.FinishSetup(context.Background(), false, "admin"); err != nil {
		t.Fatal(err)
	}
	if w := choose(h, `{"driver":"postgres","url":"postgres://u:p@good-host/db"}`); w.Code != 409 || !strings.Contains(w.Body.String(), "setup_finished") {
		t.Fatalf("after setup: %d %s", w.Code, w.Body)
	}
}
