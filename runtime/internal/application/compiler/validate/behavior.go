package validate

import (
	"fmt"
	"strings"

	"github.com/tidert/tidert/runtime/internal/application/compiler/diagnostic"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
)

var knownBehaviorProfiles = map[string]struct{}{
	"dev": {}, "coding": {}, "research": {}, "data": {}, "creative": {}, "assistant": {},
}

func (v *validator) checkBehavior() {
	if v.def.Security == nil || v.def.Security.Behavior == nil {
		return
	}
	b := v.def.Security.Behavior

	if b.Profile != "" && !strings.HasPrefix(b.Profile, "{") {
		if _, ok := knownBehaviorProfiles[b.Profile]; !ok {
			v.warnf(diagnostic.CodeUnknownEnumHint, "security.behavior.profile",
				"unknown behavior profile %q (built-ins: dev, coding, research, data, creative, assistant); it resolves to no rules unless defined in a behavior/*.yaml file", b.Profile)
		}
	}

	for i, rd := range b.RuleDefinitions {
		base := fmt.Sprintf("security.behavior.rule_definitions.%d", i)
		if rd.When != "" {
			v.enum(base+".when", string(rd.When), enumStrings(schema.AllRuleWhens))
		}
		if rd.Action != "" {
			v.enum(base+".action", string(rd.Action), enumStrings(schema.AllRuleActions))
		}
		if rd.Action == schema.RuleActionBlock && conditionUsesParamContains(rd.Condition) {
			v.warnf(diagnostic.CodeWeakSecurityMatcher, base+".condition",
				"rule %q blocks on param_contains, a plain case-insensitive substring check — a reordered or split "+
					"variant of the blocked text (flags split apart, extra spaces, a different flag order) slips "+
					"through undetected. Prefer param_matches with a regex for anything meant to actually stop a "+
					"dangerous pattern, not just its one exact spelling", rd.ID)
		}
	}

	if c := b.Classifier; c != nil {
		if c.Frequency != "" {
			v.enum("security.behavior.classifier.frequency",
				string(c.Frequency), enumStrings(schema.AllClassifierFrequencies))
		}
		if c.FrequencyN < 0 {
			v.errf(diagnostic.CodeOutOfRange, "security.behavior.classifier.frequency_n",
				"frequency_n must be >= 0 (0 = default 3) (got %d)", c.FrequencyN)
		}
		if c.Timeout < 0 {
			v.errf(diagnostic.CodeOutOfRange, "security.behavior.classifier.timeout",
				"timeout must be >= 0 seconds (0 = default 15) (got %d)", c.Timeout)
		}
		if c.MaxDirectives < 0 {
			v.errf(diagnostic.CodeOutOfRange, "security.behavior.classifier.max_directives",
				"max_directives must be >= 0 (0 = default 5) (got %d)", c.MaxDirectives)
		}
		if c.Context != nil && c.Context.HistoryDepth < 0 {
			v.errf(diagnostic.CodeOutOfRange, "security.behavior.classifier.context.history_depth",
				"history_depth must be >= 0 (got %d)", c.Context.HistoryDepth)
		}
	}
}

// conditionUsesParamContains reports whether param_contains appears anywhere
// in a rule condition tree, including nested under the all/any/not combinators.
func conditionUsesParamContains(cond map[string]any) bool {
	if cond == nil {
		return false
	}
	if _, ok := cond["param_contains"]; ok {
		return true
	}
	for _, key := range []string{"all", "any"} {
		raw, ok := cond[key]
		if !ok {
			continue
		}
		list, _ := raw.([]any)
		for _, item := range list {
			if m, ok := item.(map[string]any); ok && conditionUsesParamContains(m) {
				return true
			}
		}
	}
	if raw, ok := cond["not"]; ok {
		if m, ok := raw.(map[string]any); ok && conditionUsesParamContains(m) {
			return true
		}
	}
	return false
}
