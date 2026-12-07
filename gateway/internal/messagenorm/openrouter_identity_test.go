package messagenorm

import "testing"

func TestOpenRouter_TheDevelopersAppIsCreditedWhenNamed(t *testing.T) {
	SetAppIdentity("https://acme.example", "Acme")
	t.Cleanup(func() { appURL, appName = "", "" })
	req := &Request{Messages: []Message{{Role: "user", Content: "hi"}}}
	if !ruleOpenRouterEnsureRefererHeader.Applies(req) {
		t.Fatal("rule skipped with an app named")
	}
	ruleOpenRouterEnsureRefererHeader.Apply(req)
	if req.Headers["HTTP-Referer"] != "https://acme.example" || req.Headers["X-Title"] != "Acme" {
		t.Fatalf("%v", req.Headers)
	}
	own := &Request{Headers: map[string]string{"HTTP-Referer": "https://client.example", "X-Title": "Client"}}
	if ruleOpenRouterEnsureRefererHeader.Applies(own) {
		t.Fatal("the caller's own credit headers are replaced")
	}
}
