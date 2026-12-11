package bifrost

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/tidert/tidert/runtime/internal/infrastructure/llm"
)

func TestClaudeOnAnOpenAICompatibleBackendKeepsItsCacheMarkers(t *testing.T) {
	var got capturedBodies
	srv := got.server(t)
	svc, err := NewService(context.Background(), Config{GatewayURL: srv.URL + "/v1", ServiceSecret: "proof"})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		req     llm.ChatRequest
		markers bool
	}{
		{"claude through the gateway", llm.ChatRequest{Provider: "openai", Model: "anthropic/claude-sonnet-5.5", UserJWT: "jwt"}, true},
		{"claude on a compatible endpoint", llm.ChatRequest{BYOK: true, Provider: "openai", Model: "anthropic/claude-sonnet-5.5", APIKey: "k", BaseURL: srv.URL + "/v1"}, true},
		{"claude on a compatible endpoint with extra body", llm.ChatRequest{BYOK: true, Provider: "custom", Model: "anthropic/claude-sonnet-5.5", APIKey: "k", BaseURL: srv.URL + "/v1", ExtraBody: map[string]any{"providerOptions": map[string]any{"gateway": map[string]any{"caching": "auto"}}}}, true},
		{"another model on a compatible endpoint", llm.ChatRequest{BYOK: true, Provider: "vllm", Model: "qwen3-32b", APIKey: "k", BaseURL: srv.URL + "/v1"}, false},
	}
	for _, c := range cases {
		for _, stream := range []bool{false, true} {
			req := c.req
			req.Tools = []llm.ToolSpec{{Name: "read_file", Description: "reads a file", Parameters: map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}}}}
			req.Messages = []llm.ChatMessage{
				{Role: "system", Content: "You are a careful assistant."},
				{Role: "user", Content: "open the notes"},
				{Role: "assistant", ToolCalls: []llm.ChatToolCall{{ID: "c1", Type: "function", Name: "read_file", Arguments: map[string]any{"path": "notes.md"}}}},
				{Role: "tool", ToolCallID: "c1", Content: "the notes"},
				{Role: "user", Content: "summarise them"},
			}
			if stream {
				if err := svc.ChatStream(context.Background(), &req, discardSink{}); err != nil {
					t.Fatalf("%s stream: %v", c.name, err)
				}
			} else if _, err := svc.Chat(context.Background(), &req); err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			bodies := got.take()
			if len(bodies) != 1 {
				t.Fatalf("%s: %d requests reached the provider", c.name, len(bodies))
			}
			var body struct {
				Messages []struct {
					Role    string          `json:"role"`
					Content json.RawMessage `json:"content"`
				} `json:"messages"`
				Tools []json.RawMessage `json:"tools"`
			}
			if err := json.Unmarshal(bodies[0], &body); err != nil {
				t.Fatalf("%s: %v\n%s", c.name, err, bodies[0])
			}
			if len(body.Messages) != 5 || len(body.Tools) != 1 || !bytes.Contains(bodies[0], []byte(`"tool_call_id":"c1"`)) {
				t.Fatalf("%s stream=%v: the conversation did not reach the provider whole\n%s", c.name, stream, bodies[0])
			}
			marked := bytes.Contains(body.Messages[0].Content, []byte(`"cache_control"`)) && bytes.Contains(body.Tools[0], []byte(`"cache_control"`))
			if marked != c.markers {
				t.Fatalf("%s stream=%v: cache markers on the system prompt and the tools = %v, want %v\n%s", c.name, stream, marked, c.markers, bodies[0])
			}
		}
	}
}

type discardSink struct{}

func (discardSink) Send(*llm.ChatChunk) error { return nil }
