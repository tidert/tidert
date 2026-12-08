package bifrost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func TestGatewayCallsCarryTheDaemonServiceProof(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get(ServiceHeader)+"|"+r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"x","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer gw.Close()
	svc, err := NewService(context.Background(), Config{GatewayURL: gw.URL + "/v1", ServiceSecret: "daemon-proof"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.Chat(context.Background(), &llm.ChatRequest{
		Provider: "openai", Model: "m", UserJWT: "visitor-jwt",
		Messages: []llm.ChatMessage{{Role: "user", Content: "hello"}},
	})
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) == 0 || seen[0] != "daemon-proof|Bearer visitor-jwt" {
		t.Fatalf("the gateway must see the daemon's proof beside the user's token: %v", seen)
	}
}
