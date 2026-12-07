package middleware

import (
	"encoding/json"
	"os"
	"sort"
	"testing"
)

func TestDumpAppMiddlewareParams(t *testing.T) {
	out := os.Getenv("MIDDLEWARE_PARAMS_OUT")
	if out == "" {
		t.Skip("set MIDDLEWARE_PARAMS_OUT to write the middleware vocabulary")
	}
	names := AppNames()
	sort.Strings(names)
	data, err := json.MarshalIndent(map[string]any{
		"names":     names,
		"params":    AppParams,
		"tool_call": ToolCallNames,
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
