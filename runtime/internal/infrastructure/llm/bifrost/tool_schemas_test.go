package bifrost

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	schemas "github.com/maximhq/bifrost/core/schemas"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/context/injection"
)

func shippedToolSpecs() []llm.ToolSpec {
	var specs []llm.ToolSpec
	for _, group := range [][]llm.ToolSpec{
		injection.CallAppSpec(), injection.AskAgentSpec(), injection.ReplySpec(), injection.AskUserSpec(),
		injection.RequestConnectionSpec(), injection.RequestSecretSpec(), injection.UseSkillSpec(),
		injection.MemoryToolSpecs(), injection.AgentToolSpec(), {injection.KnowledgeSearchTool()},
	} {
		specs = append(specs, group...)
	}
	return append(specs,
		llm.ToolSpec{Name: "no_parameters", Description: "takes nothing"},
		llm.ToolSpec{Name: "edge_cases", Description: "<b>&</b>", Parameters: map[string]any{
			"type":     "object",
			"required": []any{"query", "filters"},
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "a <tag> & \"quotes\"   é 漢字", "pattern": "^[a-z]+$"},
				"filters": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type":     "object",
						"required": []string{"field"},
						"properties": map[string]any{
							"field": map[string]any{"type": "string", "enum": []string{"b", "a", "c"}},
							"value": map[string]any{"anyOf": []any{map[string]any{"type": "number", "minimum": 0.5}, map[string]any{"type": "null"}}},
						},
						"additionalProperties": false,
					},
				},
				"limit": map[string]any{"type": "integer", "default": 20, "maximum": int64(500)},
				"flag":  map[string]any{"type": "boolean", "default": true},
			},
		}},
	)
}

type capturedBodies struct {
	mu     sync.Mutex
	bodies [][]byte
}

func (c *capturedBodies) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		c.bodies = append(c.bodies, b)
		c.mu.Unlock()
		if bytes.Contains(b, []byte(`"stream":true`)) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, `data: {"id":"x","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"x","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (c *capturedBodies) take() [][]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.bodies
	c.bodies = nil
	return out
}

func TestEncodedToolSchemas_TheProviderReceivesTheSameBytes(t *testing.T) {
	var got capturedBodies
	srv := got.server(t)
	svc, err := NewService(context.Background(), Config{GatewayURL: srv.URL + "/v1", ServiceSecret: "proof"})
	if err != nil {
		t.Fatal(err)
	}
	specs := shippedToolSpecs()
	requests := map[string]*llm.ChatRequest{
		"gateway":      {Provider: "openai", Model: "gpt-5.4-mini", UserJWT: "jwt"},
		"vllm":         {BYOK: true, Provider: "vllm", Model: "qwen3-32b", APIKey: "k", BaseURL: srv.URL + "/v1"},
		"ollama":       {BYOK: true, Provider: "ollama", Model: "llama3.3", APIKey: "k", BaseURL: srv.URL},
		"sgl":          {BYOK: true, Provider: "sgl", Model: "glm-4.6", APIKey: "k", BaseURL: srv.URL},
		"compatible":   {BYOK: true, Provider: "custom", Model: "mistral-small", APIKey: "k", BaseURL: srv.URL + "/v1"},
		"deepseek-url": {BYOK: true, Provider: "vllm", Model: "deepseek-v3.2", APIKey: "k", BaseURL: srv.URL + "/v1"},
	}
	for name, req := range requests {
		req.Tools = specs
		req.Messages = []llm.ChatMessage{{Role: "system", Content: "be brief"}, {Role: "user", Content: "hello"}}
		for _, stream := range []bool{false, true} {
			encoded := svc.buildChatRequest(req)
			plain := *encoded
			params := *encoded.Params
			params.Tools = buildBifrostTools(req.Tools, false)
			plain.Params = &params
			if encodedSchemasFit(encoded.Provider, encoded.Model) {
				if _, raw := firstProperty(encoded.Params.Tools[0]).(json.RawMessage); !raw {
					t.Fatalf("%s: the request does not use the encoded schemas", name)
				}
			}
			for _, breq := range []*schemas.BifrostChatRequest{encoded, &plain} {
				send(t, svc, req, breq, stream)
			}
			bodies := got.take()
			if len(bodies) != 2 {
				t.Fatalf("%s stream=%v: %d requests reached the provider", name, stream, len(bodies))
			}
			if !bytes.Equal(bodies[0], bodies[1]) {
				t.Fatalf("%s stream=%v: the bodies differ\nencoded: %s\nplain:   %s", name, stream, bodies[0], bodies[1])
			}
			if !bytes.Contains(bodies[0], []byte(`"edge_cases"`)) {
				t.Fatalf("%s: the tools are missing from the body", name)
			}
		}
	}
}

func firstProperty(tool schemas.ChatTool) any {
	var first any
	tool.Function.Parameters.Properties.Range(func(_ string, v any) bool {
		first = v
		return false
	})
	return first
}

func send(t *testing.T, svc *Service, req *llm.ChatRequest, breq *schemas.BifrostChatRequest, stream bool) {
	t.Helper()
	bctx, cancel, route := svc.buildContext(context.Background(), req, 10*time.Second)
	defer cancel()
	defer releaseRouteInfo(route)
	if !stream {
		if _, berr := svc.client.ChatCompletionRequest(bctx, breq); berr != nil {
			t.Fatalf("chat: %+v", berr.Error)
		}
		return
	}
	ch, berr := svc.client.ChatCompletionStreamRequest(bctx, breq)
	if berr != nil {
		t.Fatalf("stream: %+v", berr.Error)
	}
	for range ch {
	}
}

func TestEncodedToolSchemas_OnlyWhereBifrostLeavesSchemasAlone(t *testing.T) {
	for _, c := range []struct {
		provider schemas.ModelProvider
		model    string
		fit      bool
	}{
		{schemas.OpenAI, "gpt-5.4-mini", true},
		{schemas.VLLM, "qwen3-32b", true},
		{schemas.Anthropic, "claude-sonnet-5-5", false},
		{schemas.Gemini, "gemini-3-pro", false},
		{schemas.Bedrock, "claude-sonnet-5-5", false},
		{schemas.OpenRouter, "openai/gpt-5.4", false},
		{schemas.VLLM, "kimi-k3", false},
		{schemas.OpenAI, "moonshotai/kimi-k3", false},
	} {
		if got := encodedSchemasFit(c.provider, c.model); got != c.fit {
			t.Errorf("%s %s: fit=%v, want %v", c.provider, c.model, got, c.fit)
		}
	}
}

func TestEncodedToolSchemas_ADifferentSchemaIsNeverServedFromTheCache(t *testing.T) {
	a := map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "string"}}}
	b := map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "integer"}}}
	c := map[string]any{"type": "object", "properties": map[string]any{"y": map[string]any{"type": "string"}}}
	seen := map[schemaPrint]string{}
	for name, raw := range map[string]map[string]any{"a": a, "b": b, "c": c} {
		p, ok := printSchema(raw)
		if !ok {
			t.Fatalf("%s: no fingerprint", name)
		}
		if other, dup := seen[p]; dup {
			t.Fatalf("%s and %s share a fingerprint", name, other)
		}
		seen[p] = name
		got, err := json.Marshal(encodedParameters(raw))
		if err != nil {
			t.Fatal(err)
		}
		want, _ := json.Marshal(convertJSONSchema(raw).Normalized())
		if !bytes.Equal(got, want) {
			t.Fatalf("%s: encoded %s, plain %s", name, got, want)
		}
	}
	reordered := map[string]any{"properties": map[string]any{"x": map[string]any{"type": "string"}}, "type": "object"}
	if p1, _ := printSchema(a); p1 != func() schemaPrint { p, _ := printSchema(reordered); return p }() {
		t.Fatal("the same schema gives two fingerprints")
	}
	if _, ok := printSchema(map[string]any{"x": struct{}{}}); ok {
		t.Fatal("a value the fingerprint cannot read must skip the cache")
	}
}
