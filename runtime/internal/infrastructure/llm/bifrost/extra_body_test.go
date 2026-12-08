package bifrost

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func TestExtraBody_ReachesTheAppsOwnProviderAndNothingElse(t *testing.T) {
	var got capturedBodies
	srv := got.server(t)
	svc, err := NewService(context.Background(), Config{GatewayURL: srv.URL + "/v1", ServiceSecret: "proof"})
	if err != nil {
		t.Fatal(err)
	}
	extra := map[string]any{
		"providerOptions": map[string]any{"gateway": map[string]any{"caching": "auto"}},
		"model":           "someone-elses", "messages": []any{}, "tools": []any{}, "stream": false, "tool_choice": "none",
	}
	ask := func(req *llm.ChatRequest) map[string]any {
		t.Helper()
		req.ExtraBody, req.Tools = extra, shippedToolSpecs()
		req.Messages = []llm.ChatMessage{{Role: "user", Content: "hello"}}
		if err := svc.ChatStream(context.Background(), req, &discard{}); err != nil {
			t.Fatal(err)
		}
		bodies := got.take()
		var body map[string]any
		if len(bodies) != 1 || json.Unmarshal(bodies[0], &body) != nil {
			t.Fatalf("%d bodies", len(bodies))
		}
		return body
	}
	own := ask(&llm.ChatRequest{BYOK: true, Provider: "custom", Model: "m1", APIKey: "k", BaseURL: srv.URL + "/v1"})
	options, _ := own["providerOptions"].(map[string]any)
	gateway, _ := options["gateway"].(map[string]any)
	if gateway["caching"] != "auto" {
		t.Fatalf("the option did not reach the provider: %v", own["providerOptions"])
	}
	if own["model"] != "m1" || own["stream"] != true || len(own["messages"].([]any)) != 1 || len(own["tools"].([]any)) == 0 || own["tool_choice"] != "auto" {
		t.Fatal("an extra option replaced what the runtime decides")
	}
	if shared := ask(&llm.ChatRequest{Provider: "openai", Model: "m1", UserJWT: "jwt"}); shared["providerOptions"] != nil {
		t.Fatal("an option for the app's own provider reached the shared gateway")
	}
}

type discard struct{}

func (discard) Send(*llm.ChatChunk) error { return nil }
