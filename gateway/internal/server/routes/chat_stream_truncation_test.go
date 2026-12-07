package routes

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"
)

// TestHasFinishReason locks in the detector that drives the truncation
// guard. A clean stream MUST emit at least one chunk where some choice
// carries a non-empty FinishReason; otherwise we treat the close as a
// truncated response.
func TestHasFinishReason(t *testing.T) {
	stop := string(schemas.BifrostFinishReasonStop)
	length := string(schemas.BifrostFinishReasonLength)
	empty := ""

	cases := []struct {
		name  string
		chunk *schemas.BifrostStreamChunk
		want  bool
	}{
		{"nil chunk", nil, false},
		{"chunk with no response", &schemas.BifrostStreamChunk{}, false},
		{
			"response with no choices",
			&schemas.BifrostStreamChunk{BifrostChatResponse: &schemas.BifrostChatResponse{}},
			false,
		},
		{
			"choice with nil finish_reason (mid-stream)",
			&schemas.BifrostStreamChunk{BifrostChatResponse: &schemas.BifrostChatResponse{
				Choices: []schemas.BifrostResponseChoice{{FinishReason: nil}},
			}},
			false,
		},
		{
			"choice with empty finish_reason",
			&schemas.BifrostStreamChunk{BifrostChatResponse: &schemas.BifrostChatResponse{
				Choices: []schemas.BifrostResponseChoice{{FinishReason: &empty}},
			}},
			false,
		},
		{
			"choice with finish_reason=stop",
			&schemas.BifrostStreamChunk{BifrostChatResponse: &schemas.BifrostChatResponse{
				Choices: []schemas.BifrostResponseChoice{{FinishReason: &stop}},
			}},
			true,
		},
		{
			"choice with finish_reason=length",
			&schemas.BifrostStreamChunk{BifrostChatResponse: &schemas.BifrostChatResponse{
				Choices: []schemas.BifrostResponseChoice{{FinishReason: &length}},
			}},
			true,
		},
		{
			"multi-choice, second has finish_reason",
			&schemas.BifrostStreamChunk{BifrostChatResponse: &schemas.BifrostChatResponse{
				Choices: []schemas.BifrostResponseChoice{
					{FinishReason: nil},
					{FinishReason: &stop},
				},
			}},
			true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := hasFinishReason(tc.chunk)
			if got != tc.want {
				t.Fatalf("hasFinishReason=%v want=%v", got, tc.want)
			}
		})
	}
}

// TestTruncationErrorPayloadShape pins the JSON shape clients see when
// the gateway detects a truncated stream — covered by writeSSEEvent's
// pooled buffer so we want to make sure the error payload survives the
// round-trip cleanly.
func TestTruncationErrorPayloadShape(t *testing.T) {
	var buf bytes.Buffer
	_ = writeSSEEvent(&buf, map[string]any{
		"error": map[string]any{
			"message":  "upstream connection closed before completion",
			"type":     "upstream_truncated",
			"category": "network",
		},
	})

	body := strings.TrimPrefix(strings.TrimRight(buf.String(), "\n"), "data: ")
	var parsed map[string]any
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		t.Fatalf("payload not valid JSON: %v\n%q", err, body)
	}
	errObj, ok := parsed["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error object: %v", parsed)
	}
	if errObj["type"] != "upstream_truncated" {
		t.Fatalf("type=%v want upstream_truncated", errObj["type"])
	}
	if errObj["category"] != "network" {
		t.Fatalf("category=%v want network", errObj["category"])
	}
}
