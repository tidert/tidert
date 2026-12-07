package channels

import (
	"encoding/json"
	"os"
	"testing"
)

func TestDumpWiredAdapters(t *testing.T) {
	out := os.Getenv("WIRED_ADAPTERS_OUT")
	if out == "" {
		t.Skip("set WIRED_ADAPTERS_OUT to write the wired adapter list")
	}
	data, err := json.Marshal(WiredAdapters)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
