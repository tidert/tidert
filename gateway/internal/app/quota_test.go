package app

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/fluxrt/fluxrt/gateway/internal/config"
)

func TestQuota_AUserOverTheLimitIsStoppedWithAClearError(t *testing.T) {
	id := newIssuer(t)
	up := newUpstream(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c) })
	g.routeAs(up, "m1", "up-model", id.token(t, "admin-1", "roles", []string{"admin"}))
	g.admin("POST", "/admin/quota/plans", map[string]any{"id": "tiny", "name": "Tiny",
		"quota_def": map[string]any{"requests": map[string]any{"per_day": map[string]any{"limit": 2}}}})
	g.admin("PUT", "/admin/quota/users/carol", map[string]any{"plan_id": "tiny"})
	up.reply = jsonReply("ok")
	tok := id.token(t, "carol")
	for i := 0; i < 2; i++ {
		if code, out := g.do("POST", "/v1/chat/completions", chatOf("q"), bearer(tok)...); code != 200 {
			t.Fatalf("request %d within the plan: %d %s", i, code, out)
		}
	}
	code, out := g.do("POST", "/v1/chat/completions", chatOf("q"), bearer(tok)...)
	if code != 429 {
		t.Fatalf("over the plan: %d %s", code, out)
	}
	var e struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(out, &e) != nil || e.Error.Message == "" {
		t.Fatalf("an OpenAI-shaped error tells the developer why: %s", out)
	}
	if up.count() != 2 {
		t.Fatalf("a refused request never reaches the provider: %d", up.count())
	}
}

func TestQuota_ParallelRequestsCannotOverrunTheLimit(t *testing.T) {
	id := newIssuer(t)
	up := newUpstream(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c) })
	g.routeAs(up, "m1", "up-model", id.token(t, "admin-1", "roles", []string{"admin"}))
	g.admin("POST", "/admin/quota/plans", map[string]any{"id": "five", "name": "Five",
		"quota_def": map[string]any{"requests": map[string]any{"per_day": map[string]any{"limit": 5}}}})
	g.admin("PUT", "/admin/quota/users/dave", map[string]any{"plan_id": "five"})
	up.reply = jsonReply("ok")
	tok := id.token(t, "dave")
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if code, _ := g.do("POST", "/v1/chat/completions", chatOf("q"), bearer(tok)...); code == 200 {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 5 || up.count() != 5 {
		t.Fatalf("30 parallel requests on a 5-request plan: %d answered, provider got %d", ok, up.count())
	}
}

func TestQuota_ARequestInFlightThatFailsDoesNotLockTheUserOut(t *testing.T) {
	id := newIssuer(t)
	up := newUpstream(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c) })
	g.routeAs(up, "m1", "up-model", id.token(t, "admin-1", "roles", []string{"admin"}))
	g.admin("POST", "/admin/quota/plans", map[string]any{"id": "one", "name": "One",
		"quota_def": map[string]any{"requests": map[string]any{"per_day": map[string]any{"limit": 1}}}})
	g.admin("PUT", "/admin/quota/users/erin", map[string]any{"plan_id": "one"})
	tok := id.token(t, "erin")

	entered := make(chan struct{})
	release := make(chan struct{})
	up.reply = func(w http.ResponseWriter, _ map[string]any) {
		close(entered)
		<-release
		w.WriteHeader(500)
	}
	done := make(chan int)
	go func() { code, _ := g.do("POST", "/v1/chat/completions", chatOf("q"), bearer(tok)...); done <- code }()
	<-entered
	if code, _ := g.do("POST", "/v1/chat/completions", chatOf("q"), bearer(tok)...); code != 429 {
		t.Fatalf("while the only allowed request is in flight, another one waits its turn: %d", code)
	}
	close(release)
	if code := <-done; code == 200 {
		t.Fatal("the first request was meant to fail upstream")
	}
	up.reply = jsonReply("ok")
	if code, out := g.do("POST", "/v1/chat/completions", chatOf("q"), bearer(tok)...); code != 200 {
		t.Fatalf("the failed request used nothing, so the user still has their one request: %d %s", code, out)
	}
}

func TestWallet_ParallelRequestsCannotSpendFarBeyondTheBalance(t *testing.T) {
	id := newIssuer(t)
	up := newUpstream(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c) })
	g.routeAs(up, "m1", "up-model", id.token(t, "admin-1", "roles", []string{"admin"}))
	g.admin("POST", "/admin/quota/plans", map[string]any{"id": "spent", "name": "Spent",
		"quota_def": map[string]any{"requests": map[string]any{"per_day": map[string]any{"limit": 1}}}})
	g.admin("PUT", "/admin/quota/users/frank", map[string]any{"plan_id": "spent"})
	tok := id.token(t, "frank")
	up.reply = jsonReplyUsage("ok", 1200, 300)
	if code, _ := g.do("POST", "/v1/chat/completions", chatOf("q"), bearer(tok)...); code != 200 {
		t.Fatal("the plan's one request")
	}
	g.admin("POST", "/admin/quota/users/frank/wallet", map[string]any{"amount_usd": 0.01})
	var wg sync.WaitGroup
	var mu sync.Mutex
	served := 0
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if code, _ := g.do("POST", "/v1/chat/completions", chatOf("q"), bearer(tok)...); code == 200 {
				mu.Lock()
				served++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	perRequest := 1200*0.0025/1000 + 300*0.01/1000
	if spent := float64(served) * perRequest; spent > 0.01+2*perRequest {
		t.Fatalf("a $0.01 wallet served %d parallel requests, $%.3f of provider cost", served, spent)
	}
}

func TestWallet_ARequestRefusedWhileTheBalanceIsHeldIsToldToRetry(t *testing.T) {
	id := newIssuer(t)
	up := newUpstream(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c) })
	g.routeAs(up, "m1", "up-model", id.token(t, "admin-1", "roles", []string{"admin"}))
	g.admin("POST", "/admin/quota/plans", map[string]any{"id": "spent", "name": "Spent",
		"quota_def": map[string]any{"requests": map[string]any{"per_day": map[string]any{"limit": 1}}}})
	g.admin("PUT", "/admin/quota/users/gina", map[string]any{"plan_id": "spent"})
	tok := id.token(t, "gina")
	up.reply = jsonReplyUsage("ok", 1200, 300)
	g.do("POST", "/v1/chat/completions", chatOf("q"), bearer(tok)...)
	g.admin("POST", "/admin/quota/users/gina/wallet", map[string]any{"amount_usd": 0.004})

	entered, release := make(chan struct{}), make(chan struct{})
	up.reply = func(w http.ResponseWriter, b map[string]any) {
		close(entered)
		<-release
		jsonReplyUsage("ok", 1200, 300)(w, b)
	}
	done := make(chan int)
	go func() { code, _ := g.do("POST", "/v1/chat/completions", chatOf("q"), bearer(tok)...); done <- code }()
	<-entered
	code, out := g.do("POST", "/v1/chat/completions", chatOf("q"), bearer(tok)...)
	var e struct {
		Error struct{ Type string } `json:"error"`
	}
	_ = json.Unmarshal(out, &e)
	if code != 429 || e.Error.Type != "wallet_in_use" {
		t.Fatalf("while the balance is held: %d %s", code, out)
	}
	close(release)
	if c := <-done; c != 200 {
		t.Fatalf("the request holding the balance is served: %d", c)
	}
}

func TestQuota_ParallelRequestsStayCloseToACostLimit(t *testing.T) {
	id := newIssuer(t)
	up := newUpstream(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c) })
	g.routeAs(up, "m1", "up-model", id.token(t, "admin-1", "roles", []string{"admin"}))
	g.admin("POST", "/admin/quota/plans", map[string]any{"id": "budget", "name": "Budget",
		"quota_def": map[string]any{"cost_usd": map[string]any{"per_day": map[string]any{"limit": 0.03}}}})
	g.admin("PUT", "/admin/quota/users/ivy", map[string]any{"plan_id": "budget"})
	tok := id.token(t, "ivy")
	up.reply = jsonReplyUsage("ok", 1200, 300)
	perRequest := 1200*0.0025/1000 + 300*0.01/1000
	if code, _ := g.do("POST", "/v1/chat/completions", chatOf("q"), bearer(tok)...); code != 200 {
		t.Fatal("first request")
	}
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); g.do("POST", "/v1/chat/completions", chatOf("q"), bearer(tok)...) }()
	}
	wg.Wait()
	if spent := float64(up.count()) * perRequest; spent > 0.03+perRequest+1e-9 {
		t.Fatalf("a 0.03 USD daily budget let %d requests through, %.3f USD", up.count(), spent)
	}
}
