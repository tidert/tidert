package schema

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestExampleApps_Parse(t *testing.T) {
	for _, rel := range []string{
		"../../../examples/chat.yaml",
		"../../../examples/scheduler.yaml",
		"../../../internal/appmgr/builtins/chat/app.yaml",
	} {
		data, err := os.ReadFile(filepath.Clean(rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		var def AppDefinition
		if err := yaml.Unmarshal(data, &def); err != nil {
			t.Fatalf("%s: yaml: %v", rel, err)
		}
		if def.App.AppID == "" {
			t.Errorf("%s: empty app_id", rel)
		}
	}
}
