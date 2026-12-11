package parse

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
)

// TestDumpSchemaIndex writes what the daemon actually accepts, keyed by yaml
// path, so a client can check its forms against the schema instead of against
// its own memory. Set SCHEMA_INDEX_OUT to a file path to produce it.
func TestDumpSchemaIndex(t *testing.T) {
	out := os.Getenv("SCHEMA_INDEX_OUT")
	if out == "" {
		t.Skip("set SCHEMA_INDEX_OUT to write the schema index")
	}
	index := map[string][]string{}
	walkSchemaIndex(reflect.TypeOf(schema.AppDefinition{}), "", 0, map[reflect.Type]bool{}, index)
	for k := range index {
		sort.Strings(index[k])
		index[k] = dedupe(index[k])
	}
	data, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d paths written to %s", len(index), out)
}

func dedupe(in []string) []string {
	out := in[:0]
	var last string
	for i, v := range in {
		if i > 0 && v == last {
			continue
		}
		out = append(out, v)
		last = v
	}
	return out
}

func walkSchemaIndex(t reflect.Type, path string, depth int, seen map[reflect.Type]bool, out map[string][]string) {
	if depth > 8 {
		return
	}
	t = deref(t)
	if t.Kind() != reflect.Struct || seen[t] {
		return
	}
	seen[t] = true
	defer delete(seen, t)

	var fields []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get("yaml")
		if tag == "-" {
			continue
		}
		name := splitTagName(tag)
		if name == "" {
			name = lowerFirst(f.Name)
		}
		ft := deref(f.Type)
		if hasFlag(tag, "inline") && ft.Kind() == reflect.Struct {
			walkSchemaIndex(ft, path, depth, seen, out)
			continue
		}
		fields = append(fields, name)

		child := name
		if path != "" {
			child = path + "." + name
		}
		switch ft.Kind() {
		case reflect.Struct:
			walkSchemaIndex(ft, child, depth+1, seen, out)
		case reflect.Slice, reflect.Array:
			walkSchemaIndex(ft.Elem(), child+"[]", depth+1, seen, out)
		case reflect.Map:
			walkSchemaIndex(ft.Elem(), child+".*", depth+1, seen, out)
		}
	}
	if isPermissive(t) {
		fields = append(fields, "*")
	}
	if len(fields) > 0 {
		out[path] = append(out[path], fields...)
	}
}
