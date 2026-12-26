package middleware_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tidert/tidert/gateway/internal/audit"
	"github.com/tidert/tidert/gateway/internal/auth"
	"github.com/tidert/tidert/gateway/internal/db/dbtest"
	mw "github.com/tidert/tidert/gateway/internal/server/middleware"
)

func TestEveryAdminWriteIsRecordedWithoutItsValues(t *testing.T) {
	pool, ctx := dbtest.Open(t)
	run, stop := context.WithCancel(ctx)
	rec := &audit.Recorder{DB: pool}
	rec.Start(run)

	r := chi.NewRouter()
	r.Use(mw.Recovery)
	r.Use(mw.Audit(rec, []string{"/admin/", "/v1/api-keys"}, false))
	var seen string
	r.Group(func(pr chi.Router) {
		pr.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				p := &auth.Principal{UserID: "u-ops", Email: "ops@example.com", TokenType: "access"}
				next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
			})
		})
		pr.Patch("/admin/credentials/{cred_id}", func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			seen = string(b)
			w.WriteHeader(http.StatusOK)
		})
		pr.Delete("/admin/quota/plans/{plan_id}", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "forbidden", http.StatusForbidden)
		})
		pr.Post("/admin/models/{alias}/boom", func(w http.ResponseWriter, r *http.Request) { panic("boom") })
		pr.Get("/admin/credentials", func(w http.ResponseWriter, r *http.Request) {})
		pr.Post("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {})
	})
	srv := httptest.NewServer(r)
	defer srv.Close()

	send := func(method, path, body string) int {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "audit-test")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	secretBody := `{"api_key":"sk-live-very-secret","label":"main","enabled":false}`
	if code := send("PATCH", "/admin/credentials/cred-9", secretBody); code != 200 {
		t.Fatalf("patch = %d", code)
	}
	if seen != secretBody {
		t.Fatalf("the handler read %q, want the whole body", seen)
	}
	send("DELETE", "/admin/quota/plans/pro", "")
	send("POST", "/admin/models/acme/boom", "{}")
	send("GET", "/admin/credentials", "")
	send("POST", "/v1/chat/completions", `{"model":"m"}`)
	stop()
	rec.Wait(5 * time.Second)

	page, err := audit.List(ctx, pool, audit.Filter{From: time.Now().Add(-time.Hour), Until: time.Now().Add(time.Hour), Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Entries) != 3 {
		t.Fatalf("%d entries, want the 3 admin writes only: %+v", len(page.Entries), page.Entries)
	}
	boom, del, patch := page.Entries[0], page.Entries[1], page.Entries[2]
	if patch.ActorID != "u-ops" || patch.ActorEmail != "ops@example.com" || patch.ActorKind != "access" || patch.Method != "PATCH" ||
		patch.Route != "/admin/credentials/{cred_id}" || patch.TargetKind != "credentials" || patch.TargetID != "cred-9" ||
		patch.Status != 200 || patch.UserAgent != "audit-test" || patch.IP == "" || strings.Join(patch.Fields, ",") != "api_key,enabled,label" {
		t.Fatalf("patch = %+v", patch)
	}
	for _, e := range page.Entries {
		if strings.Contains(strings.Join(e.Fields, " ")+e.Path+e.Route, "sk-live") {
			t.Fatal("a secret value reached the audit log")
		}
	}
	if del.Status != 403 || del.TargetKind != "quota/plans" || del.TargetID != "pro" {
		t.Fatalf("delete = %+v", del)
	}
	if boom.Status != 500 || boom.TargetKind != "models" || boom.TargetID != "acme" {
		t.Fatalf("panic = %+v", boom)
	}
}

func TestAuditCostsNothingOnTheCallPath(t *testing.T) {
	bare := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	h := mw.Audit(&audit.Recorder{}, []string{"/admin/"}, false)(bare)
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{}`))
	w := httptest.NewRecorder()
	with := testing.AllocsPerRun(1000, func() { h.ServeHTTP(w, req) })
	without := testing.AllocsPerRun(1000, func() { bare.ServeHTTP(w, req) })
	if with != without {
		t.Fatalf("a chat call costs %v allocations through the audit middleware, %v without it", with, without)
	}
}
