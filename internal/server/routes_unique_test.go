package server

import (
	"os"
	"regexp"
	"testing"
)

func TestRoutes_NoAPIPathIsDeclaredTwiceForTheSameMethod(t *testing.T) {
	src, err := os.ReadFile("routes.go")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, m := range regexp.MustCompile(`\br\.(Get|Post|Put|Delete|Patch)\("(/api/[^"]+)"`).FindAllStringSubmatch(string(src), -1) {
		seen[m[1]+" "+m[2]]++
	}
	for route, n := range seen {
		if n > 1 {
			t.Errorf("%s is declared %d times: the last one silently replaces the others", route, n)
		}
	}
}
