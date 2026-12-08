package injection

import (
	"reflect"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

func TestParamToSchema_KeepsADeclaredSchema(t *testing.T) {
	want := map[string]any{"type": []any{"number", "null"}, "minimum": 0.0}
	if got := paramToSchema(tool.ParamSpec{Name: "rate", Type: "number", Schema: want}); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
