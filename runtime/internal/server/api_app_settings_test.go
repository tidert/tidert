package server

import (
	"encoding/json"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/compiler/schema"
	dbmod "github.com/fluxrt/fluxrt/runtime/internal/modules/database"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

func TestModuleEditable(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name  string
		block schema.ModuleBlock
		want  bool
	}{
		{"unset defaults to locked/invisible", schema.ModuleBlock{}, false},
		{"explicit false stays locked", schema.ModuleBlock{Editable: &no}, false},
		{"explicit true is editable", schema.ModuleBlock{Editable: &yes}, true},
	}
	for _, c := range cases {
		if got := moduleEditable(c.block); got != c.want {
			t.Errorf("%s: moduleEditable() = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRedactSecrets_DatabaseConfig(t *testing.T) {
	schema := module.SchemaFromType(&dbmod.Config{})
	if len(schema) == 0 {
		t.Fatal("empty schema")
	}

	value := map[string]any{
		"allow_raw_dsn": true,
		"databases": []any{
			map[string]any{
				"name": "prod",
				"kind": "postgres",
				"dsn":  "postgres://u:secret@h:5432/db",
			},
		},
	}

	out := redactSecrets(deepCopyJSON(value), schema)
	b, _ := json.Marshal(out)
	got := string(b)

	if want := secretSentinel; !contains(got, want) {
		t.Fatalf("dsn not redacted: %s", got)
	}
	if contains(got, "secret@h") {
		t.Fatalf("plaintext DSN leaked: %s", got)
	}
	if !contains(got, `"name":"prod"`) || !contains(got, `"allow_raw_dsn":true`) {
		t.Fatalf("non-secret fields altered: %s", got)
	}

	if dbs := value["databases"].([]any); dbs[0].(map[string]any)["dsn"] != "postgres://u:secret@h:5432/db" {
		t.Fatal("original value was mutated")
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
