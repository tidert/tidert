package lsp

import (
	"strings"
	"testing"
)

func TestValidateAntigravitySchema_OK(t *testing.T) {
	body := `{
  "tables": [
    {
      "name": "users",
      "columns": [
        {"name": "id", "type": "uuid", "primary": true, "nullable": false},
        {"name": "email", "type": "string", "unique": true, "nullable": false}
      ],
      "indexes": [{"name": "idx_users_email", "columns": ["email"], "unique": true}]
    },
    {
      "name": "orders",
      "columns": [
        {"name": "id", "type": "uuid", "primary": true, "nullable": false},
        {"name": "user_id", "type": "uuid", "nullable": false}
      ],
      "indexes": [{"name": "idx_orders_user_id", "columns": ["user_id"], "unique": false}]
    }
  ],
  "relationships": [
    {
      "from_table": "orders",
      "from_column": "user_id",
      "to_table": "users",
      "to_column": "id",
      "type": "1:N",
      "on_delete": "restrict"
    }
  ]
}`
	d := validateJSONFile("schema.antigravity.json", body)
	for _, diag := range d {
		if diag.Severity == "error" {
			t.Fatalf("unexpected error: %+v", diag)
		}
	}
}

func TestValidateAntigravitySchema_AdvancedFeaturesOK(t *testing.T) {
	body := `{
  "tables": [
    {
      "name": "users",
      "columns": [
        {"name": "id", "type": "uuid", "primary": true, "nullable": false},
        {"name": "email", "type": "varchar(320)", "unique": true, "nullable": false, "comment": "login identity"},
        {"name": "first_name", "type": "varchar(80)", "nullable": false},
        {"name": "last_name", "type": "varchar(80)", "nullable": false},
        {"name": "full_name", "type": "text", "nullable": false, "generated": "first_name || ' ' || last_name"},
        {"name": "deleted_at", "type": "timestamp", "nullable": true}
      ],
      "indexes": [{"name": "uq_users_active_email", "columns": ["email"], "unique": true, "where": "deleted_at IS NULL"}]
    },
    {
      "name": "roles",
      "columns": [
        {"name": "id", "type": "uuid", "primary": true, "nullable": false},
        {"name": "code", "type": "varchar(40)", "unique": true, "nullable": false}
      ]
    },
    {
      "name": "user_roles",
      "columns": [
        {"name": "user_id", "type": "uuid", "primary": true, "nullable": false},
        {"name": "role_id", "type": "uuid", "primary": true, "nullable": false}
      ]
    }
  ],
  "relationships": [
    {"from_table": "user_roles", "from_column": "user_id", "to_table": "users", "to_column": "id", "type": "1:N", "on_delete": "cascade"},
    {"from_table": "user_roles", "from_column": "role_id", "to_table": "roles", "to_column": "code", "type": "1:N", "on_delete": "restrict", "on_update": "cascade"}
  ]
}`
	d := validateJSONFile("schema.antigravity.json", body)
	for _, diag := range d {
		if diag.Severity == "error" {
			t.Fatalf("unexpected error on advanced schema: %+v", diag)
		}
	}
}

func TestValidateAntigravitySchema_GeneratedWithDefaultWarns(t *testing.T) {
	body := `{
  "tables": [
    {"name": "t", "columns": [
      {"name": "id", "type": "uuid", "primary": true},
      {"name": "total", "type": "decimal(14,2)", "generated": "a * b", "default": "0"}
    ]}
  ],
  "relationships": []
}`
	d := validateJSONFile("schema.antigravity.json", body)
	found := false
	for _, diag := range d {
		if diag.Severity == "warning" && strings.Contains(diag.Message, "generated column cannot also have") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected generated+default warning, got %+v", d)
	}
}

func TestValidateAntigravitySchema_BadOnUpdate(t *testing.T) {
	body := `{
  "tables": [
    {"name": "users", "columns": [{"name": "id", "type": "uuid", "primary": true}]},
    {"name": "orders", "columns": [{"name": "id", "type": "uuid", "primary": true}, {"name": "user_id", "type": "uuid"}]}
  ],
  "relationships": [
    {"from_table": "orders", "from_column": "user_id", "to_table": "users", "to_column": "id", "type": "1:N", "on_update": "bogus"}
  ]
}`
	d := validateJSONFile("schema.antigravity.json", body)
	found := false
	for _, diag := range d {
		if diag.Severity == "error" && strings.Contains(diag.Message, "on_update must be") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected on_update error, got %+v", d)
	}
}

func TestValidateAntigravitySchema_BrokenRefs(t *testing.T) {
	body := `{
  "tables": [
    {"name": "users", "columns": [{"name": "id", "type": "uuid", "primary": true}]}
  ],
  "relationships": [
    {"from_table": "orders", "from_column": "user_id", "to_table": "users", "to_column": "id", "type": "1:N"}
  ]
}`
	d := validateJSONFile("/tmp/ws/schema.antigravity.json", body)
	found := false
	for _, diag := range d {
		if diag.Severity == "error" && strings.Contains(diag.Message, "unknown from_table") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected unknown from_table error, got %+v", d)
	}
}

func TestValidateAntigravitySchema_SetNullRequiresNullable(t *testing.T) {
	body := `{
  "tables": [
    {"name": "users", "columns": [{"name": "id", "type": "uuid", "primary": true}]},
    {"name": "orders", "columns": [
      {"name": "id", "type": "uuid", "primary": true},
      {"name": "user_id", "type": "uuid", "nullable": false}
    ]}
  ],
  "relationships": [
    {"from_table": "orders", "from_column": "user_id", "to_table": "users", "to_column": "id",
     "type": "1:N", "on_delete": "set-null"}
  ]
}`
	d := validateJSONFile("schema.antigravity.json", body)
	found := false
	for _, diag := range d {
		if diag.Severity == "error" && strings.Contains(diag.Message, "set-null requires nullable") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected set-null nullable error, got %+v", d)
	}
}

func TestValidateJSONFile_PlainJSONUntouched(t *testing.T) {
	d := validateJSONFile("notes.json", `{"hello": true}`)
	if len(d) != 0 {
		t.Fatalf("plain json should not get antigravity rules: %+v", d)
	}
}

func TestValidateJSONFile_SyntaxStillWorks(t *testing.T) {
	d := validateJSONFile("schema.antigravity.json", `{"tables": [}`)
	if len(d) == 0 || d[0].Source != "json" {
		t.Fatalf("want json syntax error, got %+v", d)
	}
}
