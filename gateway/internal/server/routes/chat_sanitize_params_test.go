package routes

import (
	"testing"

	"github.com/maximhq/bifrost/core/schemas"
)

func TestSanitizeParamsForModel_StripsSamplingOnReasoningModels(t *testing.T) {
	temp := 0.7
	tp := 0.9
	tk := 40

	cases := []struct {
		model     string
		wantStrip bool
	}{
		{"gpt-5", true},
		{"gpt-5-mini", true},
		{"gpt-5o-2025-04-12", true},
		{"GPT-5-NANO", true},
		{"openai/gpt-5", true},
		{"o1", true},
		{"o1-preview", true},
		{"o1-mini-2024-09-12", true},
		{"o3", true},
		{"o3-mini", true},
		{"o4", true},
		{"o4-mini", true},

		{"gpt-4o", false},
		{"gpt-4o-mini", false},
		{"gpt-4-turbo", false},
		{"claude-opus-4-7", false},
		{"claude-sonnet-4-6", false},
		{"deepseek-chat", false},
		{"openai/gpt-4o", false},
	}

	for _, tc := range cases {
		t.Run(tc.model, func(t *testing.T) {
			temp2 := temp
			tp2 := tp
			tk2 := tk
			p := &schemas.ChatParameters{
				Temperature: &temp2,
				TopP:        &tp2,
				TopK:        &tk2,
			}
			sanitizeParamsForModel(p, tc.model)
			stripped := p.Temperature == nil && p.TopP == nil && p.TopK == nil
			if stripped != tc.wantStrip {
				t.Fatalf("model=%q stripped=%v want=%v (temp=%v top_p=%v top_k=%v)",
					tc.model, stripped, tc.wantStrip, p.Temperature, p.TopP, p.TopK)
			}
		})
	}
}

func TestSanitizeParamsForModel_NilSafe(t *testing.T) {
	sanitizeParamsForModel(nil, "gpt-5")
}
