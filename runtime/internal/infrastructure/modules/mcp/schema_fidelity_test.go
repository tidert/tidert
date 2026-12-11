package mcp

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/tidert/tidert/runtime/internal/domain/tool"
)

func TestServerSchemas_ReachTheModelWhole(t *testing.T) {
	const raw = `{"type":"object","required":["lines"],"properties":{
		"rate":{"type":["number","null"],"minimum":0,"maximum":100},
		"template":{"anyOf":[{"type":"object","properties":{"subject":{"type":"string"},"body":{"type":"string"}}},{"type":"null"}]},
		"lines":{"type":"array","minItems":1,"items":{"type":"object","required":["label"],"properties":{"label":{"type":"string"},"amount":{"type":"number"}}}},
		"name":{"type":"string","description":"A name.","pattern":"^[a-z]+$"},
		"status":{"type":"string","enum":["open","closed"]}}}`
	var in map[string]any
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatal(err)
	}
	spec := tool.Spec{Name: "t", Params: schemaToParams(in)}
	b, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	var carried tool.Spec
	if err := json.Unmarshal(b, &carried); err != nil {
		t.Fatal(err)
	}
	got := carried.ToJSONSchema()["parameters"].(map[string]any)["properties"].(map[string]any)
	for name, want := range in["properties"].(map[string]any) {
		if !reflect.DeepEqual(got[name], want) {
			t.Errorf("%s: the model reads %v, the server declared %v", name, got[name], want)
		}
	}
	got["rate"].(map[string]any)["type"] = "changed"
	again := carried.ToJSONSchema()["parameters"].(map[string]any)["properties"].(map[string]any)
	if reflect.DeepEqual(again["rate"], got["rate"]) {
		t.Error("changing one tool list changed the next one")
	}
}

func TestServerSchemas_AReferenceIsNeverSentAlone(t *testing.T) {
	params := schemaToParams(map[string]any{
		"type":       "object",
		"$defs":      map[string]any{"Line": map[string]any{"type": "object"}},
		"properties": map[string]any{"lines": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/$defs/Line"}}},
	})
	b, _ := json.Marshal(tool.Spec{Params: params}.ToJSONSchema())
	if string(b) == "" || len(params) != 1 || params[0].Schema != nil || params[0].Type != "array" {
		t.Fatalf("a schema that points outside itself keeps its simple form: %s", b)
	}
}
