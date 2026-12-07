package routes

import (
	"encoding/json"
	"testing"

	schemas "github.com/maximhq/bifrost/core/schemas"
)

func TestNeedsRawResponseCapture(t *testing.T) {
	for _, p := range []string{"deepseek", "zhipu", "zai", "glm", "moonshot", "kimi", "xiaomi", "mimo", "yi", "01ai"} {
		if !needsRawResponseCapture(p) {
			t.Fatalf("%q must require raw response capture", p)
		}
	}
	for _, p := range []string{"openai", "anthropic", "gemini", "", "unknown_provider"} {
		if needsRawResponseCapture(p) {
			t.Fatalf("%q should not require raw response capture", p)
		}
	}
}

func TestExtractPromptCacheHitTokens(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		wantRead  int
		wantWrite int
		wantOK    bool
	}{
		{
			"real shape with hit tokens",
			`{"usage":{"prompt_tokens":1000,"completion_tokens":200,"total_tokens":1200,"prompt_cache_hit_tokens":800,"prompt_cache_miss_tokens":200}}`,
			800, 0, true,
		},
		{
			"zero hit tokens",
			`{"usage":{"prompt_tokens":100,"completion_tokens":10,"prompt_cache_hit_tokens":0,"prompt_cache_miss_tokens":100}}`,
			0, 0, false,
		},
		{
			"missing usage entirely",
			`{"id":"x"}`,
			0, 0, false,
		},
		{
			"malformed json",
			`{not json`,
			0, 0, false,
		},
		{
			"empty body",
			``,
			0, 0, false,
		},
		{
			"negative hit tokens rejected",
			`{"usage":{"prompt_cache_hit_tokens":-5}}`,
			0, 0, false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			read, write, ok := extractPromptCacheHitTokens([]byte(c.raw))
			if ok != c.wantOK || read != c.wantRead || write != c.wantWrite {
				t.Fatalf("got (%d,%d,%v) want (%d,%d,%v)", read, write, ok, c.wantRead, c.wantWrite, c.wantOK)
			}
		})
	}
}

func TestRawResponseBytes(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want string
	}{
		{"json.RawMessage", json.RawMessage(`{"a":1}`), `{"a":1}`},
		{"byte slice", []byte(`{"b":2}`), `{"b":2}`},
		{"string", `{"c":3}`, `{"c":3}`},
		{"nil", nil, ""},
		{"unsupported type", 42, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := string(rawResponseBytes(c.in))
			if got != c.want {
				t.Fatalf("got %q want %q", got, c.want)
			}
		})
	}
}

func TestFallbackCacheTokensFromRaw(t *testing.T) {
	for _, slug := range []string{"deepseek", "zhipu", "zai", "glm", "moonshot", "kimi", "xiaomi", "mimo", "yi", "01ai"} {
		t.Run(slug+" with raw response extracts hit tokens", func(t *testing.T) {
			extra := schemas.BifrostResponseExtraFields{
				RawResponse: json.RawMessage(`{"usage":{"prompt_cache_hit_tokens":500}}`),
			}
			read, write, ok := fallbackCacheTokensFromRaw(slug, extra)
			if !ok || read != 500 || write != 0 {
				t.Fatalf("got (%d,%d,%v)", read, write, ok)
			}
		})
	}

	t.Run("unregistered provider never attempts extraction", func(t *testing.T) {
		extra := schemas.BifrostResponseExtraFields{
			RawResponse: json.RawMessage(`{"usage":{"prompt_cache_hit_tokens":500}}`),
		}
		_, _, ok := fallbackCacheTokensFromRaw("openai", extra)
		if ok {
			t.Fatal("openai must never use the deepseek extractor")
		}
	})

	t.Run("deepseek with no raw response captured returns false", func(t *testing.T) {
		_, _, ok := fallbackCacheTokensFromRaw("deepseek", schemas.BifrostResponseExtraFields{})
		if ok {
			t.Fatal("no raw response present, must not fabricate a result")
		}
	})
}
