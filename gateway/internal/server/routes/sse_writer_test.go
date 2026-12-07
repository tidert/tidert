package routes

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestWriteSSEEvent_FormatsCorrectly(t *testing.T) {
	var buf bytes.Buffer
	payload := map[string]any{"id": "x", "choices": []any{}}
	if err := writeSSEEvent(&buf, payload); err != nil {
		t.Fatalf("writeSSEEvent: %v", err)
	}
	got := buf.String()
	if !strings.HasPrefix(got, "data: ") {
		t.Fatalf("missing SSE prefix: %q", got)
	}
	if !strings.HasSuffix(got, "\n\n") {
		t.Fatalf("missing SSE terminator: %q", got)
	}
	// Body must be parseable JSON between the prefix and the trailing
	// blank line.
	body := strings.TrimPrefix(got, "data: ")
	body = strings.TrimRight(body, "\n")
	var roundtrip map[string]any
	if err := json.Unmarshal([]byte(body), &roundtrip); err != nil {
		t.Fatalf("body not valid JSON: %v\n%q", err, body)
	}
	if roundtrip["id"] != "x" {
		t.Fatalf("payload corrupted: %v", roundtrip)
	}
}

func TestWriteSSELiteral_FormatsCorrectly(t *testing.T) {
	var buf bytes.Buffer
	if err := writeSSELiteral(&buf, "[DONE]"); err != nil {
		t.Fatalf("writeSSELiteral: %v", err)
	}
	want := "data: [DONE]\n\n"
	if buf.String() != want {
		t.Fatalf("literal mismatch: got %q want %q", buf.String(), want)
	}
}

func TestWriteSSEEvent_PayloadRoundTrips(t *testing.T) {
	// HTML chars get escaped by json.Marshal — that's stdlib default
	// and matches the previous fmt.Fprintf path. The browser SSE
	// consumer decodes JSON before render, so the escaping is invisible
	// to end users. We only assert round-trip equality.
	var buf bytes.Buffer
	original := map[string]any{"html": "<b>hi</b> & co"}
	_ = writeSSEEvent(&buf, original)
	body := strings.TrimPrefix(strings.TrimRight(buf.String(), "\n"), "data: ")
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("body not valid JSON: %v", err)
	}
	if got["html"] != "<b>hi</b> & co" {
		t.Fatalf("round-trip mismatch: got %v", got["html"])
	}
}

// Benchmark side-by-side with the old fmt.Fprintf approach so we can
// document the real-world delta.
func BenchmarkSSE_Old_Fprintf(b *testing.B) {
	payload := makeStreamPayload()
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		w := io.Discard
		buf, _ := json.Marshal(payload)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", buf)
	}
}

func BenchmarkSSE_New_PooledBuffer(b *testing.B) {
	payload := makeStreamPayload()
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = writeSSEEvent(io.Discard, payload)
	}
}

func makeStreamPayload() map[string]any {
	// Representative streaming delta with ~80 tokens of content.
	return map[string]any{
		"id":      "chatcmpl-abc",
		"object":  "chat.completion.chunk",
		"created": 1717450000,
		"model":   "claude-sonnet-4-6",
		"choices": []map[string]any{{
			"index": 0,
			"delta": map[string]any{
				"role":    "assistant",
				"content": "Voici un texte d'environ quatre-vingts tokens représentatif d'un chunk SSE typique. Le modèle continue d'écrire et produit des deltas à intervalle régulier — c'est exactement le scénario que la gateway sert en streaming.",
			},
			"finish_reason": nil,
		}},
	}
}
