package brand

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var productNameInString = regexp.MustCompile(`"[^"\n]*(FluxRT|X-FluxRT-|fluxrt-gateway|fluxrt_signin|approve_in_fluxrt|@fluxrt\.)[^"\n]*"`)

var formerNamesKeptOnPurpose = map[string]bool{
	"internal/brand/headers.go":        true,
	"gateway/internal/wire/headers.go": true,
}

func TestNoProductNameReachesUsersOrTheirSystems(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, dir := range []string{"internal", "pkg", "gateway/internal", "gateway/cmd"} {
		_ = filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			if rel, _ := filepath.Rel(root, p); formerNamesKeptOnPurpose[rel] {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return nil
			}
			for i, line := range strings.Split(string(b), "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), "//") {
					continue
				}
				if productNameInString.MatchString(line) {
					rel, _ := filepath.Rel(root, p)
					found = append(found, rel+":"+strconv.Itoa(i+1))
				}
			}
			return nil
		})
	}
	if len(found) > 0 {
		t.Fatalf("%d strings name the product to users or their systems; use brand.Name() or a neutral word:\n%s", len(found), strings.Join(found, "\n"))
	}
}
