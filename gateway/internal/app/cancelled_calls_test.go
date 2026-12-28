package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/tidert/tidert/gateway/internal/config"
)

func TestCancelled_ACallItsCallerStopsIsNotAFailureOfTheModelOrItsProvider(t *testing.T) {
	id := newIssuer(t)
	first, second := newUpstream(t), newUpstream(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c); c.Traces.Enabled = true })
	g.adminAuth = bearer(id.token(t, "admin-1", "roles", []string{"admin"}))
	g.route(first, "m1", "up-model")
	g.routeExtra(second, "m1", "up-model", 2)
	reached, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	first.reply = func(http.ResponseWriter, map[string]any) {
		close(reached)
		<-release
	}
	second.reply = jsonReply("from second")

	body, _ := json.Marshal(chatOf("hello"))
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "POST", g.url+"/v1/chat/completions", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+id.token(t, "alice"))
	hungUp := make(chan struct{})
	go func() {
		defer close(hungUp)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the call never reached its provider")
	}
	cancel()
	<-hungUp

	var rows []usageRow
	eventually(t, "alice's usage row", func() bool { rows = g.usageOf("alice"); return len(rows) == 1 })
	if rows[0].errClass != "client_disconnect" {
		t.Errorf("a call its caller stopped is recorded as %q", rows[0].errClass)
	}

	first.reply = jsonReply("from first")
	if code, out := g.do("POST", "/v1/chat/completions", chatOf("hello again"), bearer(id.token(t, "bob"))...); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	if first.count() != 2 || second.count() != 0 {
		t.Errorf("a provider was set aside because a caller hung up: first called %d times, second %d", first.count(), second.count())
	}

	var stats struct {
		Models []struct {
			Calls     int              `json:"calls"`
			Errors    int              `json:"errors"`
			Cancelled int              `json:"cancelled"`
			TopErrors []map[string]any `json:"top_errors"`
		} `json:"models"`
	}
	var out []byte
	eventually(t, "both calls in the traces", func() bool {
		_, out = g.do("GET", "/admin/traces/stats", nil, g.adminAuth...)
		return json.Unmarshal(out, &stats) == nil && len(stats.Models) == 1 && stats.Models[0].Calls == 2
	})
	if m := stats.Models[0]; m.Errors != 0 || m.Cancelled != 1 || len(m.TopErrors) != 0 {
		t.Errorf("the model's calls: %s", out)
	}
}

func TestCancelled_UsageLeavesCallsTheirCallerStoppedOutOfTheErrors(t *testing.T) {
	g := newGateway(t, nil)
	for i, c := range []struct {
		class  string
		status any
	}{{"", nil}, {"client_disconnect", nil}, {"gateway_error", 499}, {"upstream_error", 502}} {
		var class any
		if c.class != "" {
			class = c.class
		}
		if _, err := g.pool.Exec(context.Background(), `INSERT INTO gateway_usage_events (user_id, provider, model, latency_ms, error_class, upstream_status, created_at) VALUES ('alice', 'openai', 'm1', 100, $1, $2, $3)`,
			class, c.status, time.Now().UTC().Add(-time.Duration(i+1)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	var live struct {
		Requests int `json:"requests"`
		Errors   int `json:"errors"`
	}
	_, out := g.do("GET", "/admin/usage/live?window_seconds=60", nil, g.adminAuth...)
	if err := json.Unmarshal(out, &live); err != nil || live.Requests != 4 || live.Errors != 1 {
		t.Errorf("live: %v %s", err, out)
	}
	var list struct {
		Summary struct {
			Requests int `json:"requests"`
			Errors   int `json:"errors"`
		} `json:"summary"`
	}
	_, out = g.do("GET", "/admin/usage/requests?days=1", nil, g.adminAuth...)
	if err := json.Unmarshal(out, &list); err != nil || list.Summary.Requests != 4 || list.Summary.Errors != 1 {
		t.Errorf("requests: %v %s", err, out)
	}
}
