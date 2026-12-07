package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/gateway/internal/config"
)

func TestMetrics_RandomPathsDoNotGrowTheMetrics(t *testing.T) {
	g := newGateway(t, func(c *config.Config) { c.MetricsPublic = true })
	for i := 0; i < 50; i++ {
		g.do("GET", fmt.Sprintf("/probe-%d", i), nil)
		g.do("GET", fmt.Sprintf("/admin/models/alias-%d", i), nil)
	}
	_, out := g.do("GET", "/metrics", nil)
	if strings.Contains(string(out), "probe-") || strings.Contains(string(out), "alias-") {
		t.Fatal("a path a caller chose became a metric label")
	}
	if !strings.Contains(string(out), `path="/admin/models/{alias}"`) {
		t.Fatal("routes are labelled by their pattern")
	}
}

func TestMetrics_ClosedUnlessATokenOrTheOperatorOpensThem(t *testing.T) {
	closed := newGateway(t, nil)
	if code, _ := closed.do("GET", "/metrics", nil); code != 404 {
		t.Fatalf("no token configured: /metrics answered %d", code)
	}
	guarded := newGateway(t, func(c *config.Config) { c.MetricsToken = "scrape-secret" })
	if code, _ := guarded.do("GET", "/metrics", nil); code != 401 {
		t.Fatalf("without the token: %d", code)
	}
	if code, _ := guarded.do("GET", "/metrics", nil, "Authorization", "Bearer wrong"); code != 401 {
		t.Fatalf("with a wrong token: %d", code)
	}
	if code, out := guarded.do("GET", "/metrics", nil, "Authorization", "Bearer scrape-secret"); code != 200 || !strings.Contains(string(out), "fluxrt_gateway_") {
		t.Fatalf("with the token: %d", code)
	}
	if code, _ := guarded.do("POST", "/metrics", nil, "Authorization", "Bearer scrape-secret"); code != 405 {
		t.Fatalf("only GET reads metrics: %d", code)
	}
}
