package ctxinject

import (
	"strings"
	"testing"
)

var bigPrompt = strings.Repeat("You are a careful assistant. Follow the rules below exactly and never invent facts.\n", 250)

func BenchmarkExpand_PromptWithoutVariables(b *testing.B) {
	d := Data{Company: map[string]any{"company_name": "Boulangerie Martin"}}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if !strings.Contains(bigPrompt, "{{") {
			continue
		}
		ExpandNamespaces(bigPrompt, d, "company", "agent")
	}
}

func BenchmarkExpand_PromptWithVariables(b *testing.B) {
	p := "You answer for {{company.company_name}}.\n{{#if company.city}}City: {{company.city}}{{/if}}\n{{agent.booking | default \"book\"}}\n" + bigPrompt
	d := Data{Company: map[string]any{"company_name": "Boulangerie Martin", "city": "Lyon"}, Agent: map[string]any{"booking": "request"}}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		ExpandNamespaces(p, d, "company", "agent")
	}
}
