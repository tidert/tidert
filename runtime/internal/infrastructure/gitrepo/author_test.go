package gitrepo

import (
	"strings"
	"testing"

	"github.com/tidert/tidert/runtime/internal/platform/brand"
)

func TestCommitsAreSignedWithTheOperatorsBrand(t *testing.T) {
	brand.Set("", "", "")
	t.Setenv("TIDE_SERVER__BRAND_NAME", "")
	t.Setenv("TIDE_SERVER__GIT_AUTHOR_NAME", "")
	t.Setenv("TIDE_SERVER__GIT_AUTHOR_EMAIL", "")
	sig := signature()
	if strings.Contains(strings.ToLower(sig.Name+sig.Email), "tide") {
		t.Fatalf("an agent's commit names a product by default: %s <%s>", sig.Name, sig.Email)
	}
	t.Setenv("TIDE_SERVER__BRAND_NAME", "Acme")
	t.Setenv("TIDE_SERVER__GIT_AUTHOR_EMAIL", "agent@acme.example")
	if sig := signature(); sig.Name != "Acme" || sig.Email != "agent@acme.example" {
		t.Fatalf("an agent's commit carries the operator's brand: %s <%s>", sig.Name, sig.Email)
	}
}
