package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/gateway/internal/config"
)

type usageRow struct {
	user               string
	prompt, completion int
	cost               float64
	errClass           string
}

func (g *gateway) usageOf(user string) []usageRow {
	g.t.Helper()
	rows, err := g.pool.Query(context.Background(), `SELECT user_id, prompt_tokens, completion_tokens, total_cost_usd, COALESCE(error_class, '') FROM gateway_usage_events WHERE user_id = $1`, user)
	if err != nil {
		g.t.Fatal(err)
	}
	defer rows.Close()
	var out []usageRow
	for rows.Next() {
		var r usageRow
		if err := rows.Scan(&r.user, &r.prompt, &r.completion, &r.cost, &r.errClass); err != nil {
			g.t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func TestBilling_AStreamedAnswerIsBilledToItsUserWithItsTokensAndCost(t *testing.T) {
	id := newIssuer(t)
	up := newUpstream(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c) })
	adminless := g
	_ = adminless
	g.routeAs(up, "m1", "up-model", id.token(t, "admin-1", "roles", []string{"admin"}))
	up.reply = sse(textChunk("chatcmpl-1", "hi"), finishChunk("chatcmpl-1", 1200, 300))

	code, events := g.stream(chatOf("hello"), bearer(id.token(t, "alice"))...)
	if code != 200 || events[len(events)-1] != "[DONE]" {
		t.Fatalf("%d %v", code, events)
	}
	so, _ := up.last()["stream_options"].(map[string]any)
	if so["include_usage"] != true {
		t.Fatalf("the provider must be asked for the stream's usage, got stream_options=%v", up.last()["stream_options"])
	}
	var rows []usageRow
	eventually(t, "alice's usage row", func() bool { rows = g.usageOf("alice"); return len(rows) == 1 })
	r := rows[0]
	want := 1200*0.0025/1000 + 300*0.01/1000
	if r.prompt != 1200 || r.completion != 300 || math.Abs(r.cost-want) > 1e-9 || r.errClass != "" {
		t.Fatalf("row %+v, want 1200/300 tokens and $%.6f", r, want)
	}
}

func TestBilling_AClientThatHangsUpMidStreamStillPaysForWhatWasGenerated(t *testing.T) {
	id := newIssuer(t)
	up := newUpstream(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c) })
	g.routeAs(up, "gpt-4o", "gpt-4o", id.token(t, "admin-1", "roles", []string{"admin"}))
	release := make(chan struct{})
	up.reply = func(w http.ResponseWriter, _ map[string]any) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		f := w.(http.Flusher)
		for i := 0; i < 20; i++ {
			b, _ := json.Marshal(textChunk("chatcmpl-1", "word "))
			fmt.Fprintf(w, "data: %s\n\n", b)
			f.Flush()
		}
		<-release
	}
	defer close(release)

	body, _ := json.Marshal(map[string]any{"model": "gpt-4o", "stream": true, "messages": []any{map[string]any{"role": "user", "content": strings.Repeat("context ", 500)}}})
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "POST", g.url+"/v1/chat/completions", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+id.token(t, "bob"))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(resp.Body)
	for n := 0; n < 10 && sc.Scan(); {
		if strings.HasPrefix(sc.Text(), "data: ") {
			n++
		}
	}
	cancel()
	resp.Body.Close()

	var rows []usageRow
	eventually(t, "bob's usage row", func() bool { rows = g.usageOf("bob"); return len(rows) == 1 })
	if rows[0].prompt < 400 || rows[0].completion < 10 || rows[0].cost <= 0 {
		t.Fatalf("the prompt and the generated words were paid to the provider, so they are billed: %+v", rows[0])
	}
}
