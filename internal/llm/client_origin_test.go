package llm

import "testing"

func TestClientFillsTheAppOriginOnce(t *testing.T) {
	calls := 0
	c := &Client{AppOriginOf: func(appID string) string {
		calls++
		if appID == "my-agent" {
			return "studio"
		}
		return ""
	}}
	if got := c.originOf("my-agent", ""); got != "studio" {
		t.Fatalf("got %q", got)
	}
	if got := c.originOf("my-agent", "hub"); got != "hub" {
		t.Fatalf("a set origin must be kept, got %q", got)
	}
	if got := c.originOf("", ""); got != "" {
		t.Fatalf("no app means no origin, got %q", got)
	}
	if calls != 1 {
		t.Fatalf("lookup calls = %d", calls)
	}
	if got := (&Client{}).originOf("my-agent", ""); got != "" {
		t.Fatalf("no resolver means no origin, got %q", got)
	}
}
