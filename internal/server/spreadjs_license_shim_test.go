package server

import (
	"strings"
	"testing"
)

func TestSpreadJSLicenseShimEmpty(t *testing.T) {
	t.Setenv("FLUXRT_SPREADJS_LICENSE", "")
	t.Setenv("FLUXRT_SPREADJS_DESIGNER_LICENSE", "")
	if got := spreadJSLicenseShim(); got != "" {
		t.Fatalf("want empty, got %q", got)
	}
}

func TestSpreadJSLicenseShimInjects(t *testing.T) {
	t.Setenv("FLUXRT_SPREADJS_LICENSE", `key"with\chars`)
	t.Setenv("FLUXRT_SPREADJS_DESIGNER_LICENSE", "designer-key")
	got := spreadJSLicenseShim()
	if !strings.Contains(got, `window.FLUXRT_SPREADJS_LICENSE="key\"with\\chars"`) {
		t.Fatalf("sheets key not quoted: %s", got)
	}
	if !strings.Contains(got, `window.FLUXRT_SPREADJS_DESIGNER_LICENSE="designer-key"`) {
		t.Fatalf("designer key missing: %s", got)
	}
	html := []byte("<html><head></head><body></body></html>")
	out := injectThemeShim(html)
	if !strings.Contains(string(out), "FLUXRT_SPREADJS_LICENSE") {
		t.Fatal("shim not injected into html")
	}
}
