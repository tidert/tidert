package app

import (
	"encoding/json"
	"net/http"
	"testing"
)

func status(code int, body string) func(http.ResponseWriter, map[string]any) {
	return func(w http.ResponseWriter, _ map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}
}

func TestFailover_ABrokenProviderFallsBackToTheNextRoute(t *testing.T) {
	for _, stream := range []bool{false, true} {
		bad, good := newUpstream(t), newUpstream(t)
		g := newGateway(t, nil)
		g.route(bad, "m1", "up-model")
		g.routeExtra(good, "m1", "up-model", 2)
		bad.reply = status(500, `{"error":{"message":"boom","type":"server_error"}}`)
		good.reply = jsonReply("saved")
		if stream {
			good.reply = sse(textChunk("chatcmpl-1", "saved"), finishChunk("chatcmpl-1", 3, 1))
			code, events := g.stream(chatOf("hi"))
			if code != 200 || len(events) < 2 || good.count() != 1 {
				t.Fatalf("stream: %d %v (good got %d)", code, events, good.count())
			}
			continue
		}
		code, out := g.do("POST", "/v1/chat/completions", chatOf("hi"))
		if code != 200 || good.count() != 1 {
			t.Fatalf("unary: %d %s (good got %d)", code, out, good.count())
		}
	}
}

func TestErrors_TheClientGetsTheProvidersStatusAndAnOpenAIError(t *testing.T) {
	for _, tc := range []struct {
		code int
		body string
	}{
		{429, `{"error":{"message":"Rate limit reached","type":"rate_limit_error"}}`},
		{400, `{"error":{"message":"This model's maximum context length is 128000 tokens","type":"invalid_request_error","code":"context_length_exceeded"}}`},
		{401, `{"error":{"message":"Incorrect API key","type":"invalid_request_error"}}`},
	} {
		for _, stream := range []bool{false, true} {
			up := newUpstream(t)
			g := newGateway(t, nil)
			g.route(up, "m1", "up-model")
			up.reply = status(tc.code, tc.body)
			body := chatOf("hi")
			body["stream"] = stream
			code, out := g.do("POST", "/v1/chat/completions", body)
			var e struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			_ = json.Unmarshal(out, &e)
			if code != tc.code || e.Error.Message == "" {
				t.Errorf("provider %d (stream=%v): client got %d %s", tc.code, stream, code, out)
			}
		}
	}
}
