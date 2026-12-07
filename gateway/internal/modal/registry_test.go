package modal

import "testing"

// The dynamic-provider contract: operators create provider rows from
// the dashboard with an arbitrary slug and a compat dialect; the
// registry must find the implementation via slug OR dialect, slug
// winning on conflict.
func TestImplFor_SlugThenCompatFallback(t *testing.T) {
	m := map[string]string{
		"openai":     "openai-impl",
		"elevenlabs": "elevenlabs-impl",
		"mock":       "mock-impl",
	}

	cases := []struct {
		name   string
		slug   string
		compat string
		want   string
		found  bool
	}{
		{"builtin slug, empty compat (pre-compat row)", "openai", "", "openai-impl", true},
		{"dashboard provider via openai compat", "speaches", "openai", "openai-impl", true},
		{"dashboard provider via openai_compat dialect", "vllm-local", "openai_compat", "openai-impl", true},
		{"second elevenlabs account via compat", "elevenlabs-eu", "elevenlabs", "elevenlabs-impl", true},
		{"slug wins over compat", "mock", "openai", "mock-impl", true},
		{"unknown slug + unknown compat", "acme", "custom", "", false},
		{"unknown slug + empty compat", "acme", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := implFor(m, tc.slug, tc.compat)
			if ok != tc.found {
				t.Fatalf("found=%v, want %v", ok, tc.found)
			}
			if got != tc.want {
				t.Fatalf("impl=%q, want %q", got, tc.want)
			}
		})
	}
}

func TestModalDialect_NormalizesOpenAICompat(t *testing.T) {
	if got := modalDialect("openai_compat"); got != "openai" {
		t.Fatalf("openai_compat → %q, want openai", got)
	}
	if got := modalDialect("elevenlabs"); got != "elevenlabs" {
		t.Fatalf("elevenlabs → %q, want elevenlabs", got)
	}
}
