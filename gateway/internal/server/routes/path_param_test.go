package routes

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestAPathParameterArrivesAsItIsStoredEvenWhenItHoldsAColon(t *testing.T) {
	var got string
	r := chi.NewRouter()
	r.Get("/admin/users/{user_id}/quota-state", func(_ http.ResponseWriter, req *http.Request) { got = pathParam(req, "user_id") })
	for _, path := range []string{"/admin/users/rellay%3A8d1f/quota-state", "/admin/users/rellay:8d1f/quota-state"} {
		got = ""
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
		if got != "rellay:8d1f" {
			t.Fatalf("%s: the handler read %q, want rellay:8d1f", path, got)
		}
	}
}

func TestNoHandlerReadsAPathParameterAroundPathParam(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "path_param.go" {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(src), "chi.URLParam(") {
			t.Errorf("%s reads chi.URLParam: use pathParam, or an id with ':' matches nothing", f)
		}
	}
}
