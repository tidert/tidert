package mcp

import (
	"encoding/json"
	"testing"
)

func BenchmarkPlainSchema(b *testing.B) {
	var in map[string]any
	_ = json.Unmarshal([]byte(`{"type":"object","required":["lines"],"properties":{"rate":{"type":"number"},"name":{"type":"string","description":"A name."},"status":{"type":"string","enum":["open","closed"]},"lines":{"type":"array","items":{"type":"object","properties":{"label":{"type":"string"},"amount":{"type":"number"}}}}}}`), &in)
	for b.Loop() {
		schemaToParams(in)
	}
}
