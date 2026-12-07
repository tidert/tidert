package schema

import (
	"encoding/json"
	"testing"
)

func TestNormalizeServersBareList(t *testing.T) {
	out, bad := NormalizeServers([]any{"github", "notion"})
	if len(bad) != 0 {
		t.Fatalf("unexpected bad: %v", bad)
	}
	for _, id := range []string{"github", "notion"} {
		if _, ok := out[id]; !ok {
			t.Fatalf("missing %q", id)
		}
	}
}

func TestNormalizeServersEmptyRefDecodesClean(t *testing.T) {
	out, bad := NormalizeServers(map[string]any{"memory": map[string]any{}})
	if len(bad) != 0 {
		t.Fatalf("unexpected bad: %v", bad)
	}
	if _, ok := out["memory"]; !ok {
		t.Fatal("empty ref must still produce a server entry")
	}
}

func TestNormalizeServersInline(t *testing.T) {
	out, bad := NormalizeServers(map[string]any{
		"custom": map[string]any{
			"transport": "stdio",
			"command":   "/bin/srv",
			"args":      []any{"--port", "auto"},
		},
	})
	if len(bad) != 0 {
		t.Fatalf("unexpected bad: %v", bad)
	}
	s := out["custom"]
	if s.Transport != MCPTransportStdio || s.Command != "/bin/srv" {
		t.Fatalf("inline decode wrong: %+v", s)
	}
	if len(s.Args) != 2 {
		t.Fatalf("inline args wrong: %+v", s)
	}
}

func TestNormalizeServersShorthandToExtra(t *testing.T) {
	out, _ := NormalizeServers(map[string]any{"github": map[string]any{"token": "abc"}})
	s := out["github"]
	if s.Extra["token"] != "abc" {
		t.Fatalf("catalog shorthand must land in Extra, got %+v", s.Extra)
	}
}

func TestNormalizeServersMalformed(t *testing.T) {
	_, bad := NormalizeServers(map[string]any{"x": 123})
	if len(bad) != 1 || bad[0] != "x" {
		t.Fatalf("malformed entry must be reported, got %v", bad)
	}
}

// MCPServerConfig.Extra/MCPServerSandbox.Extra had the same json:"-" tag as
// HookCondition/HookAction did before that fix - same shape of bug, in case
// any future code path json.Marshal's an MCPServerConfig directly instead of
// going through NormalizeServers' yaml.Marshal/Unmarshal round-trip (which
// this package's own decodeServer already uses, and was never affected by
// this - it doesn't touch encoding/json at all). Defensive, not a confirmed
// live bug: traced the real path and MCPServerConfig is always freshly
// decoded from a plain map[string]any via YAML, never itself round-tripped
// through the .dgc's JSON encoder.
func TestMCPServerConfig_JSONRoundTrip_PreservesExtra(t *testing.T) {
	c := MCPServerConfig{
		Command: "npx",
		Extra:   map[string]any{"api_token": "secret-123"},
	}
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var got MCPServerConfig
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if got.Command != "npx" {
		t.Errorf("Command = %q, want %q", got.Command, "npx")
	}
	if got.Extra["api_token"] != "secret-123" {
		t.Errorf("Extra[api_token] = %v, want %q (dropped by round-trip)", got.Extra["api_token"], "secret-123")
	}
}
