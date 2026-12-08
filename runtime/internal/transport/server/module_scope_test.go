package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/modulescope"
)

func TestModuleScope_TheTokensProductWinsOverThePageOrigin(t *testing.T) {
	reg, err := modulescope.Parse(`{"sales":{"hosts":["sales.example.com"]},"workspace":{"hosts":["example.com"]}}`)
	if err != nil {
		t.Fatal(err)
	}
	d := &Daemon{scope: reg}
	var seen string
	h := d.moduleScope(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = modulescope.ModuleOf(r.Context()) }))
	call := func(module string) string {
		req := httptest.NewRequest("GET", "/api/apps", nil)
		req.Header.Set("Origin", "https://example.com")
		if module != "" {
			req = req.WithContext(withClaims(req.Context(), &VerifierClaims{Raw: map[string]any{"module": module}}))
		}
		seen = ""
		h.ServeHTTP(httptest.NewRecorder(), req)
		return seen
	}
	if got := call("sales"); got != "sales" {
		t.Fatalf("a token that carries its product decides, whatever page calls: %q", got)
	}
	if got := call(""); got != "workspace" {
		t.Fatalf("an older token without a product falls back to the page's origin: %q", got)
	}
}
