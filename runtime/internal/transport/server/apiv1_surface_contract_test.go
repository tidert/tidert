package server

import (
	"os"
	"sort"
	"strings"
	"testing"
)

const v1SurfaceFile = "testdata/v1_surface.txt"

func v1CurrentSurface() []string {
	var out []string
	for path, ops := range v1OpenAPIPaths() {
		for method := range ops {
			out = append(out, "route "+strings.ToUpper(method)+" "+path)
		}
	}
	var walk func(prefix string, schema map[string]any)
	walk = func(prefix string, schema map[string]any) {
		props, _ := schema["properties"].(map[string]any)
		for name, sub := range props {
			out = append(out, "field "+prefix+"."+name)
			if m, ok := sub.(map[string]any); ok {
				walk(prefix+"."+name, m)
			}
		}
	}
	for name, schema := range v1OpenAPISchemas() {
		out = append(out, "object "+name)
		if m, ok := schema.(map[string]any); ok {
			walk(name, m)
		}
	}
	sort.Strings(out)
	return out
}

func TestV1SurfaceContract_NothingPublishedIsRemovedOrRenamed(t *testing.T) {
	raw, err := os.ReadFile(v1SurfaceFile)
	if err != nil {
		t.Fatalf("%s lists the published /v1 surface: %v", v1SurfaceFile, err)
	}
	published := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		published[line] = true
	}
	current := map[string]bool{}
	var added []string
	for _, line := range v1CurrentSurface() {
		current[line] = true
		if !published[line] {
			added = append(added, line)
		}
	}
	var removed []string
	for line := range published {
		if !current[line] {
			removed = append(removed, line)
		}
	}
	sort.Strings(removed)
	if len(removed) > 0 {
		t.Errorf("/v1 promises applications that nothing is removed or renamed (docs-site/docs/versioning.md#the-v1-api), and these are gone:\n  %s\nPut them back; a breaking change goes to /v2.", strings.Join(removed, "\n  "))
	}
	if len(added) > 0 {
		t.Errorf("new /v1 surface, which stays for the life of /v1 once released:\n  %s\nDocument it, then add these lines to %s.", strings.Join(added, "\n  "), v1SurfaceFile)
	}
}
