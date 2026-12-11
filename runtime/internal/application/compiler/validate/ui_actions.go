package validate

import (
	"fmt"
	"regexp"

	"github.com/tidert/tidert/runtime/internal/application/compiler/diagnostic"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/compiler/suggest"
)

// CheckUIActions validates ui.tool_renderers and ui.message_actions: every
// `ref` must name a real ui.widgets.inline pane (a typo here fails silently
// in the browser - the client just never mounts anything), and every regex
// pattern must actually compile.
func CheckUIActions(file string, def *schema.AppDefinition, bag *diagnostic.Bag) {
	if def.UI == nil {
		return
	}
	inline := map[string]bool{}
	if def.UI.Widgets != nil {
		for name := range def.UI.Widgets.Inline {
			inline[name] = true
		}
	}

	pool := make([]string, 0, len(inline))
	for name := range inline {
		pool = append(pool, name)
	}

	checkRef := func(ref, path string) {
		if ref == "" || inline[ref] {
			return
		}
		d := diagnostic.Errorf(diagnostic.CodeBadEnum, posUnknown,
			"%s: no ui.widgets.inline entry named %q", path, ref)
		if s, ok := suggest.Closest(ref, pool, 2); ok {
			d = d.WithSuggestion(s, fmt.Sprintf("did you mean %q?", s))
		}
		bag.Add(d)
	}

	checkRegex := func(pattern, path string) {
		if pattern == "" {
			return
		}
		if _, err := regexp.Compile(pattern); err != nil {
			bag.Add(diagnostic.Errorf(diagnostic.CodeBadRegex, posUnknown,
				"%s: invalid regex %q: %s", path, pattern, err.Error()))
		}
	}

	if tr := def.UI.ToolRenderers; tr != nil {
		for name, entry := range tr.ByName {
			checkRef(entry.Ref, fmt.Sprintf("ui.tool_renderers.by_name.%s.ref", name))
		}
		for pattern, entry := range tr.ByPattern {
			checkRegex(pattern, fmt.Sprintf("ui.tool_renderers.by_pattern.%s", pattern))
			checkRef(entry.Ref, fmt.Sprintf("ui.tool_renderers.by_pattern.%s.ref", pattern))
		}
	}

	if ma := def.UI.MessageActions; ma != nil {
		for i, rule := range ma.Rules {
			checkRef(rule.Ref, fmt.Sprintf("ui.message_actions.rules.%d.ref", i))
			checkRegex(rule.Match.ToolPattern, fmt.Sprintf("ui.message_actions.rules.%d.match.tool_pattern", i))
			checkRegex(rule.Match.ContentRegex, fmt.Sprintf("ui.message_actions.rules.%d.match.content_regex", i))
		}
	}
}
