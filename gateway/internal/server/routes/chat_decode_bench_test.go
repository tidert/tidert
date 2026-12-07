package routes

import (
	"encoding/json"
	"strings"
	"testing"
)

func bigChatBody(b testing.TB) []byte {
	b.Helper()
	msgs := make([]map[string]any, 0, 200)
	for i := 0; i < 200; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		msgs = append(msgs, map[string]any{"role": role, "content": strings.Repeat("token ", 330)})
	}
	body, err := json.Marshal(map[string]any{
		"model": "m", "stream": true, "messages": msgs, "temperature": 0.2,
		"reasoning_effort": "high", "top_k": 40,
		"tools": []any{map[string]any{"type": "function", "function": map[string]any{"name": "f", "parameters": map[string]any{"type": "object"}}}},
	})
	if err != nil {
		b.Fatal(err)
	}
	return body
}

func BenchmarkDecodeChatRequest(b *testing.B) {
	body := bigChatBody(b)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := decodeChatRequest(body); err != nil {
			b.Fatal(err)
		}
	}
}
