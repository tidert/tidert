package messagenorm

import "testing"

// TestClassifyValidationError verifies the pattern-matching catches
// the known shapes and lets unrelated errors through.
func TestClassifyValidationError(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		expected string // pattern name or "" for "not a validation error"
	}{
		{
			name:     "deepseek_missing_content",
			body:     "missing field " + "`content`" + " at line 1 column 42369",
			expected: "missing_field_content",
		},
		{
			name:     "missing_tool_call_id",
			body:     "missing field " + "`tool_call_id`",
			expected: "missing_field_tool_call_id",
		},
		{
			name:     "anthropic_max_tokens_required",
			body:     `{"error": {"message": "max_tokens: Field required"}}`,
			expected: "max_tokens_required",
		},
		{
			name:     "mistral_args_string",
			body:     `messages[2].tool_calls[0].function.arguments: Input should be a valid string`,
			expected: "arguments_must_be_string",
		},
		{
			name:     "auth_error_not_validation",
			body:     `{"error": {"message": "Invalid API key"}}`,
			expected: "",
		},
		{
			name:     "quota_error_not_validation",
			body:     `{"error": {"message": "Rate limit exceeded for organization"}}`,
			expected: "",
		},
		{
			name:     "content_policy_not_validation",
			body:     `{"error": {"message": "The response was blocked due to policy violation"}}`,
			expected: "",
		},
		{
			name:     "empty_body",
			body:     "",
			expected: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyValidationError("test_provider", tc.body)
			if got != tc.expected {
				t.Errorf("expected pattern %q, got %q for body %q", tc.expected, got, tc.body)
			}
		})
	}
}

// TestShouldRetryAggressively verifies the whitelist of retriable
// patterns. New patterns: extend the test + the function.
func TestShouldRetryAggressively(t *testing.T) {
	retriable := []string{
		"missing_field_content",
		"max_tokens_required",
		"system_role_unsupported",
	}
	for _, p := range retriable {
		if !ShouldRetryAggressively(p) {
			t.Errorf("%s should be retriable", p)
		}
	}
	nonRetriable := []string{
		"unknown_pattern",
		"",
		"tool_choice_required_object",
	}
	for _, p := range nonRetriable {
		if ShouldRetryAggressively(p) {
			t.Errorf("%s should NOT be retriable", p)
		}
	}
}

// TestAggressiveNormalize_DropsRiskyParams verifies the aggressive
// pass strips everything except the safest minimum.
func TestAggressiveNormalize_DropsRiskyParams(t *testing.T) {
	req := &Request{
		Messages: []Message{{Role: "user", Content: "hi"}},
		Params: map[string]any{
			"max_tokens":          1024,
			"temperature":         0.7,
			"top_p":               0.9,
			"parallel_tool_calls": true,
			"response_format":     map[string]any{"type": "json"},
			"stream":              true,
		},
	}
	AggressiveNormalize(req, "openai", "gpt-4o")
	for _, k := range []string{"temperature", "top_p", "parallel_tool_calls", "response_format"} {
		if _, ok := req.Params[k]; ok {
			t.Errorf("aggressive should have stripped %s", k)
		}
	}
	if _, ok := req.Params["max_tokens"]; !ok {
		t.Error("aggressive should keep max_tokens")
	}
	if _, ok := req.Params["stream"]; !ok {
		t.Error("aggressive should keep stream")
	}
}

// TestAggressiveNormalize_ForcesContent verifies even tool messages
// with non-string content get coerced.
func TestAggressiveNormalize_ForcesContent(t *testing.T) {
	req := &Request{
		Messages: []Message{
			{Role: "assistant", Content: nil},
			{Role: "tool", Content: map[string]any{"weird": "shape"}, ToolCallID: "c1"},
		},
	}
	AggressiveNormalize(req, "openai", "gpt-4o")
	if req.Messages[0].Content != "" {
		t.Errorf("nil content should become empty string, got %v", req.Messages[0].Content)
	}
	if _, ok := req.Messages[1].Content.(string); !ok {
		t.Errorf("weird tool content should be coerced to string, got %T", req.Messages[1].Content)
	}
}
