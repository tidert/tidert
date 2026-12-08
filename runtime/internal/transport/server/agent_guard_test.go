package server

import "testing"

func TestAgentGuard_TheOwnersRulesForOneAgent(t *testing.T) {
	g, ok := parseGuard(`{
		"approve": ["connector.gmail_send_email", "*publish*"],
		"deny": ["web.fetch", "bash"],
		"limits": [{"tool": "connector.gmail_send_email", "param": "to", "allow": ["contact@acme-green.example", "@acme-green.example"]}]
	}`)
	if !ok {
		t.Fatal("a guard with rules is active")
	}
	cases := []struct {
		module, action string
		args           map[string]any
		want           string
	}{
		{"web", "fetch", nil, "deny"},
		{"bash", "run", nil, "deny"},
		{"connector", "gmail_send_email", map[string]any{"to": "contact@acme-green.example"}, "approve"},
		{"connector", "gmail_send_email", map[string]any{"to": "Chris <c.lee@acme-green.example>"}, "approve"},
		{"connector", "gmail_send_email", map[string]any{"to": "client@partner.example"}, "deny"},
		{"connector", "gmail_send_email", map[string]any{"to": []any{"contact@acme-green.example", "x@evil.com"}}, "deny"},
		{"connector", "linkedin_publish_post", nil, "approve"},
		{"tasks", "create", nil, ""},
	}
	for _, c := range cases {
		if got, _ := g.verdict(c.module, c.action, c.args); got != c.want {
			t.Errorf("%s.%s %v: got %q, want %q", c.module, c.action, c.args, got, c.want)
		}
	}
	if _, ok := parseGuard(""); ok {
		t.Fatal("no rules, no guard")
	}
	if _, ok := parseGuard(`{"approve":[]}`); ok {
		t.Fatal("empty rules are no guard")
	}
}

func TestAgentGuard_OnlyWallsAnAgentOffEverySystemButItsOwn(t *testing.T) {
	g, ok := parseGuard(`{"only": ["notion", "google_drive"], "deny": ["notion_archive_page"]}`)
	if !ok {
		t.Fatal("an only list is a guard")
	}
	cases := []struct {
		module, action, want string
	}{
		{"connector", "notion_query_database", ""},
		{"connector", "notion.create_page", ""},
		{"connector", "google_drive_list_files", ""},
		{"connector", "notion_archive_page", "deny"},
		{"connector", "gmail_send_email", "deny"},
		{"connector", "email.get_message", "deny"},
		{"web", "search", "deny"},
		{"http", "get", "deny"},
		{"tasks", "create", ""},
		{"memory", "remember", ""},
	}
	for _, c := range cases {
		if got, _ := g.verdict(c.module, c.action, nil); got != c.want {
			t.Errorf("%s.%s: got %q, want %q", c.module, c.action, got, c.want)
		}
	}
	web, _ := parseGuard(`{"only": ["web", "notion"]}`)
	if got, _ := web.verdict("web", "search", nil); got != "" {
		t.Errorf("web in the only list keeps the web: got %q", got)
	}
}

func TestAgentGuard_TheOwnersYesOnlyWhenItMatters(t *testing.T) {
	g, ok := parseGuard(`{"when": [
		{"tool": "*invoice*send*", "param": "amount", "op": "gt", "value": 500},
		{"tool": "*send_email", "param": "to", "op": "not_in", "value": ["@acme-green.example"]},
		{"tool": "*quote*", "param": "quote.total", "op": "gte", "value": "10 000"}
	]}`)
	if !ok {
		t.Fatal("conditions are a guard")
	}
	cases := []struct {
		action string
		args   map[string]any
		want   string
	}{
		{"pennylane_invoice_send", map[string]any{"amount": 120.0}, ""},
		{"pennylane_invoice_send", map[string]any{"amount": "1 250,50 €"}, "approve"},
		{"pennylane_invoice_send", map[string]any{"amount": "a lot"}, "approve"},
		{"pennylane_invoice_send", map[string]any{}, ""},
		{"gmail_send_email", map[string]any{"to": "awa@acme-green.example"}, ""},
		{"gmail_send_email", map[string]any{"to": []any{"awa@acme-green.example", "client@partner.example"}}, "approve"},
		{"sellsy_quote_create", map[string]any{"quote": map[string]any{"total": 9999}}, ""},
		{"sellsy_quote_create", map[string]any{"quote": map[string]any{"total": 10000}}, "approve"},
	}
	for _, c := range cases {
		if got, _ := g.verdict("connector", c.action, c.args); got != c.want {
			t.Errorf("%s %v: got %q, want %q", c.action, c.args, got, c.want)
		}
	}
}

func TestAgentGuard_ACustomerNeverReachesTheOwnersSystems(t *testing.T) {
	customer := cachedGuard{customer: true}
	cases := []struct {
		module, action, want string
	}{
		{"connector", "gmail_list_messages", "deny"},
		{"connector", "email.get_message", "deny"},
		{"bash", "run", "deny"},
		{"filesystem", "read", "deny"},
		{"web", "fetch", "deny"},
		{"mcp_github", "search", "deny"},
		{"connector", "google_calendar_create_event", ""},
		{"payments", "request_payment", ""},
		{"payments", "customer_note", ""},
		{"phone", "whatsapp", ""},
		{"memory", "remember", ""},
		{"tasks", "create", ""},
	}
	for _, c := range cases {
		if got, _ := customer.verdict(c.module, c.action, nil); got != c.want {
			t.Errorf("customer chat %s.%s: got %q, want %q", c.module, c.action, got, c.want)
		}
	}
	owner := cachedGuard{}
	if got, _ := owner.verdict("connector", "gmail_list_messages", nil); got != "" {
		t.Fatalf("the owner's own sessions keep every tool: %q", got)
	}
	ruled := cachedGuard{customer: true, ok: true, g: agentGuard{Approve: []string{"payments.request_payment"}}}
	if got, _ := ruled.verdict("payments", "request_payment", nil); got != "approve" {
		t.Fatalf("the owner's rules still apply in a customer chat: %q", got)
	}
}
