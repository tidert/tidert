package catalog

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	bgchannels "github.com/tidert/tidert/runtime/internal/application/background/channels"
	"gopkg.in/yaml.v3"
)

func TestManifestCoversRuntimeConfig(t *testing.T) {
	cases := []struct {
		manifest string
		runtime  any
	}{
		{"channels.yaml", bgchannels.ModuleConfig{}},
	}
	for _, tc := range cases {
		t.Run(tc.manifest, func(t *testing.T) {
			declared := manifestConfigKeys(t, tc.manifest)
			read := yamlFieldNames(reflect.TypeOf(tc.runtime))

			for _, k := range read {
				if !declared[k] {
					t.Errorf("%s reads %q but the manifest does not declare it: an app using it fails to compile", tc.manifest, k)
				}
			}
			for k := range declared {
				if !contains(read, k) {
					t.Errorf("the manifest declares %q but %T never reads it: an app setting it changes nothing", k, tc.runtime)
				}
			}
		})
	}
}

func manifestConfigKeys(t *testing.T, name string) map[string]bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "manifests", name))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		ConfigSchema map[string]any `yaml:"config_schema"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for k := range doc.ConfigSchema {
		out[k] = true
	}
	return out
}

func yamlFieldNames(t reflect.Type) []string {
	var out []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := strings.Split(f.Tag.Get("yaml"), ",")[0]
		if tag == "-" || tag == "" {
			continue
		}
		out = append(out, tag)
	}
	return out
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
