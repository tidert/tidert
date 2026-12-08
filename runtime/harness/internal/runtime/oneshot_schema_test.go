package runtime

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func TestValidateOneShotOutput_NoSchemaDefAcceptsAnyJSON(t *testing.T) {
	out := &schema.OutputConfig{Type: schema.OutputJSON}
	if _, err := validateOneShotOutput(out, `{"anything":"goes"}`); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateOneShotOutput_RejectsNonJSON(t *testing.T) {
	out := &schema.OutputConfig{Type: schema.OutputJSON}
	if _, err := validateOneShotOutput(out, `not json`); err == nil {
		t.Fatal("expected an error for non-JSON output")
	}
}

func TestValidateOneShotOutput_MatchesSchema(t *testing.T) {
	out := &schema.OutputConfig{
		Type: schema.OutputJSON,
		SchemaDef: map[string]any{
			"type":     "object",
			"required": []any{"answer"},
			"properties": map[string]any{
				"answer":     map[string]any{"type": "string"},
				"confidence": map[string]any{"type": "number"},
			},
		},
	}
	if _, err := validateOneShotOutput(out, `{"answer":"yes","confidence":0.9}`); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateOneShotOutput_RejectsMissingRequiredField(t *testing.T) {
	out := &schema.OutputConfig{
		Type: schema.OutputJSON,
		SchemaDef: map[string]any{
			"type":     "object",
			"required": []any{"answer"},
		},
	}
	_, err := validateOneShotOutput(out, `{"other":"value"}`)
	if err == nil {
		t.Fatal("expected a missing-required-field error")
	}
}

func TestValidateOneShotOutput_RejectsWrongFieldType(t *testing.T) {
	out := &schema.OutputConfig{
		Type: schema.OutputJSON,
		SchemaDef: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"confidence": map[string]any{"type": "number"},
			},
		},
	}
	_, err := validateOneShotOutput(out, `{"confidence":"not-a-number"}`)
	if err == nil {
		t.Fatal("expected a wrong-type error")
	}
}
