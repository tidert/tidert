package channels

import (
	"encoding/json"
	"os"
	"testing"
)

func TestDumpAdapterParams(t *testing.T) {
	out := os.Getenv("ADAPTER_PARAMS_OUT")
	if out == "" {
		t.Skip("set ADAPTER_PARAMS_OUT to write the adapter config vocabulary")
	}
	data, err := json.MarshalIndent(map[string]any{
		"wired":  WiredAdapters,
		"params": AdapterParams,
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
