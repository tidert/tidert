package validate

import (
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/diagnostic"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func TestBusinessVariables_AnUndeclaredPlaceholderIsFlagged(t *testing.T) {
	def := &schema.AppDefinition{
		App: schema.AppMeta{Identity: &schema.AppIdentity{JobSheet: []schema.JobQuestion{
			{ID: "posts_per_week", Label: "Posts"},
			{ID: "city", Label: "Ville", Shared: true},
		}}},
		Agents: []schema.Agent{{ID: "main", SystemPrompt: "Tu es {{agent.name}}. {{agent.mission}}\n" +
			"{{agent.posts_per_week}} posts, {{agent.post_per_week}}.\n" +
			"À {{company.city}} ({{company.zip}}), {{company.website | default \"sans site\"}}.\n" +
			"{{#if company.phone}}Tél : {{company.phone}}{{/if}}"}},
	}
	bag := diagnostic.NewBag()
	CheckBusinessVariables(def, bag)
	var got []string
	for _, d := range bag.ByCode(diagnostic.CodeUndeclaredVariable) {
		got = append(got, d.Message)
	}
	joined := strings.Join(got, "\n")
	if len(got) != 3 || !strings.Contains(joined, "{{agent.post_per_week}}") || !strings.Contains(joined, "{{company.zip}}") || !strings.Contains(joined, "{{company.phone}}") {
		t.Fatalf("a typo, an unasked company fact and a bare use inside a block are flagged, builtins, declared ids, defaults and conditions are not:\n%s", joined)
	}
}
