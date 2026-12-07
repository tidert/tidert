package middleware

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func sentinelFor(p Param) (any, []string) {
	switch p.Type {
	case "integer":
		return 4242, []string{"4242"}
	case "boolean":
		return true, []string{"true"}
	case "string_list":
		return []any{"sentinel-" + p.Name}, []string{"sentinel-" + p.Name}
	default:
		if len(p.Enum) > 0 {
			return p.Enum[len(p.Enum)-1], []string{p.Enum[len(p.Enum)-1]}
		}
		return "sentinel-" + p.Name, []string{"sentinel-" + p.Name}
	}
}

func rendered(v any) string {
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Ptr {
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return fmt.Sprintf("%+v", v)
	}
	var b strings.Builder
	for i := 0; i < rv.NumField(); i++ {
		f := rv.Field(i)
		if !f.CanInterface() {
			f = reflect.NewAt(f.Type(), f.Addr().UnsafePointer()).Elem()
		}
		fmt.Fprintf(&b, "%+v ", f.Interface())
	}
	return b.String()
}

var hexAddr = regexp.MustCompile(`0x[0-9a-f]+`)

func TestEveryDeclaredMiddlewareParamIsRead(t *testing.T) {
	for name, params := range AppParams {
		t.Run(name, func(t *testing.T) {
			ctor, ok := builtins[name]
			if !ok {
				t.Fatalf("%q is declared but the runtime has no constructor for it", name)
			}
			full := map[string]any{}
			for _, p := range params {
				value, _ := sentinelFor(p)
				full[p.Name] = value
			}
			build := func(cfg map[string]any) string {
				mw, err := ctor(cfg, Deps{})
				if err != nil {
					t.Fatalf("%s refused a config built from its own declared keys: %v", name, err)
				}
				return hexAddr.ReplaceAllString(rendered(mw), "PTR")
			}
			withAll := build(full)
			for _, p := range params {
				without := map[string]any{}
				for k, v := range full {
					if k != p.Name {
						without[k] = v
					}
				}
				if build(without) == withAll {
					t.Errorf("%s declares %q but dropping it changes nothing in the built middleware: the form would show a field that does not act", name, p.Name)
				}
			}
		})
	}
}

func TestEveryBuiltinDeclaresItsParams(t *testing.T) {
	for name := range builtins {
		if _, ok := AppParams[name]; !ok {
			t.Errorf("middleware %q is built by the runtime but declares no vocabulary, so its form has nothing to draw", name)
		}
	}
}
