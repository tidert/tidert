package brand

import (
	"strings"
	"testing"
)

func TestBrand_NeutralUntilTheOperatorNamesIt(t *testing.T) {
	Set("", "", "")
	t.Setenv("FLUXRT_SERVER__BRAND_NAME", "")
	t.Setenv("FLUXRT_SERVER__GIT_AUTHOR_NAME", "")
	t.Setenv("FLUXRT_SERVER__GIT_AUTHOR_EMAIL", "")
	n, e := GitAuthor()
	for _, s := range []string{Name(), n, e} {
		if strings.Contains(strings.ToLower(s), "fluxrt") {
			t.Fatalf("a default names a product: %q", s)
		}
	}
	t.Setenv("FLUXRT_SERVER__BRAND_NAME", "Acme")
	if Name() != "Acme" {
		t.Fatalf("a worker reads the brand from its environment: %q", Name())
	}
	if n, _ := GitAuthor(); n != "Acme" {
		t.Fatalf("commits are signed with the brand by default: %q", n)
	}
	Set("Acme", "Acme Bot", "bot@acme.example")
	t.Cleanup(func() { Set("", "", "") })
	if n, e := GitAuthor(); Name() != "Acme" || n != "Acme Bot" || e != "bot@acme.example" {
		t.Fatalf("configured: %q %q %q", Name(), n, e)
	}
}
