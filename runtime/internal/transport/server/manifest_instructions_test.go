package server

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/compiler"
)

func TestManifest_NoInstructionOfAnyExampleAppReachesSomeoneWhoDoesNotOwnIt(t *testing.T) {
	files, _ := filepath.Glob("../../../examples/*/app.yaml")
	nested, _ := filepath.Glob("../../../examples/*/*/app.yaml")
	files = append(files, nested...)
	if len(files) == 0 {
		t.Fatal("no example app found")
	}
	c := compiler.New()
	compiled := 0
	for _, f := range files {
		res, err := c.Compile(filepath.Dir(f))
		if err != nil || res == nil || res.Definition == nil {
			continue
		}
		compiled++
		raw, _ := json.Marshal(res.Definition)
		var secrets []string
		var walk func(path string, v any)
		walk = func(path string, v any) {
			switch x := v.(type) {
			case map[string]any:
				for k, y := range x {
					walk(path+"."+k, y)
				}
			case []any:
				for _, y := range x {
					walk(path+"[]", y)
				}
			case string:
				// An approval's reason is written for the person asked to approve, shown on the request itself.
				public := strings.HasPrefix(path, ".app.") || strings.HasPrefix(path, ".templates[].description") || strings.HasPrefix(path, ".ui.") || strings.HasPrefix(path, ".runtime.input.") || strings.HasPrefix(path, ".runtime.output.") ||
					path == ".tools.capabilities.approve[].reason"
				if len(x) > 160 && !public {
					secrets = append(secrets, x)
				}
			}
		}
		var full any
		_ = json.Unmarshal(raw, &full)
		walk("", full)
		for name, view := range map[string]any{"another user": redactedManifest(res.Definition), "a visitor": visitorManifest(res.Definition)} {
			out, _ := json.Marshal(view)
			var shown any
			_ = json.Unmarshal(out, &shown)
			var texts []string
			var collect func(v any)
			collect = func(v any) {
				switch x := v.(type) {
				case map[string]any:
					for _, y := range x {
						collect(y)
					}
				case []any:
					for _, y := range x {
						collect(y)
					}
				case string:
					texts = append(texts, x)
				}
			}
			collect(shown)
			for _, s := range secrets {
				for _, got := range texts {
					if got == s {
						t.Fatalf("%s: %s reads an instruction of the app: %.120q", filepath.Base(filepath.Dir(f)), name, s)
					}
				}
			}
			if strings.Contains(string(out), "system_prompt") || strings.Contains(string(out), "\"instructions\"") {
				t.Fatalf("%s: %s gets an instruction field", filepath.Base(filepath.Dir(f)), name)
			}
		}
	}
	if compiled != len(files) {
		t.Fatalf("%d of %d builtin apps compiled", compiled, len(files))
	}
}
