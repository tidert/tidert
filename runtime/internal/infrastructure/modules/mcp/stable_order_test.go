package mcp

import (
	"reflect"
	"strconv"
	"testing"
)

func TestServerSchemas_AlwaysInTheSameOrder(t *testing.T) {
	props, required := map[string]any{}, []any{}
	for i := range 20 {
		props["p"+strconv.Itoa(i)] = map[string]any{"type": "string"}
		required = append(required, "p"+strconv.Itoa(i))
	}
	in := map[string]any{"type": "object", "properties": props, "required": required}
	first := schemaToParams(in)
	for range 20 {
		if !reflect.DeepEqual(schemaToParams(in), first) {
			t.Fatal("the same tool is described in another order: no provider can reuse its prompt cache")
		}
	}
}
