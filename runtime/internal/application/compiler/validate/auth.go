package validate

import (
	"fmt"
	"strings"

	"github.com/tidert/tidert/runtime/internal/application/compiler/diagnostic"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
)

func (v *validator) checkBrainAuth() {
	for i, a := range v.def.Agents {
		v.brainAuth(a.Brain, fmt.Sprintf("agents.%d.brain", i))
	}
}

func (v *validator) brainAuth(b schema.Brain, base string) {
	if b.Provider != "" && !isLocalProvider(b.Provider) && !hasAuth(b) {
		v.errf(diagnostic.CodeBrainNoAuth, base,
			"provider %q requires credential, provider_id, or config.api_key", b.Provider)
	}
	if b.Provider != "" && !isLocalProvider(b.Provider) {
		if k, isEnvTemplate := envTemplateAPIKey(b); isEnvTemplate {
			v.warnf(diagnostic.CodeBrainEnvTemplateKey, base+".config.api_key",
				"config.api_key is %q - an environment-variable template that only resolves "+
					"against the DAEMON's own environment, not something most users can set. "+
					"This makes the app BYOK (expects the caller's own credential), which is "+
					"probably not intended: to route through the gateway instead, use "+
					"config.api_key: placeholder", k)
		}
	}
	if b.Fallback != nil {
		v.brainAuth(*b.Fallback, base+".fallback")
	}
}

// envTemplateAPIKey reports whether config.api_key is an unresolved
// `{{env.X}}` template - the exact pattern that silently turns a gateway-
// intended app into a BYOK one requiring the daemon's own environment,
// found the hard way authoring the Builder's own "Ask AI" assistant app.
func envTemplateAPIKey(b schema.Brain) (string, bool) {
	v, ok := b.Config["api_key"]
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "{{env.") {
		return s, true
	}
	return "", false
}

func (v *validator) checkBrainModel() {
	for i, a := range v.def.Agents {
		base := fmt.Sprintf("agents.%d", i)
		if strings.TrimSpace(a.Brain.Provider) == "" && strings.TrimSpace(a.Brain.Model) == "" {
			v.errf(diagnostic.CodeBrainNoModel, base,
				"agent %q has no brain: it cannot answer anything", a.ID)
			continue
		}
		v.brainModel(a.Brain, base+".brain", a.ID)
	}
}

func (v *validator) brainModel(b schema.Brain, base, agentID string) {
	if strings.TrimSpace(b.Model) == "" {
		v.errf(diagnostic.CodeBrainNoModel, base,
			"agent %q has no model: every turn fails with \"model is required\"", agentID)
	}
	if b.Fallback != nil {
		v.brainModel(*b.Fallback, base+".fallback", agentID)
	}
}

func (v *validator) checkAgentInstructions() {
	for i, a := range v.def.Agents {
		if strings.TrimSpace(a.SystemPrompt) != "" || strings.TrimSpace(a.Prompt) != "" {
			continue
		}
		if strings.TrimSpace(a.Role) != "" || strings.TrimSpace(a.Specialty) != "" {
			continue
		}
		if a.Instructions != nil && strings.TrimSpace(a.Instructions.File) != "" {
			continue
		}
		v.warnf(diagnostic.CodeAgentNoInstructions, fmt.Sprintf("agents.%d.system_prompt", i),
			"agent %q has nothing telling it what to do: no system_prompt, role or specialty, so it answers as a generic assistant", a.ID)
	}
}

func (v *validator) checkFallback() {
	for i, a := range v.def.Agents {
		if a.Brain.Fallback == nil {
			continue
		}
		f := a.Brain.Fallback
		if f.Provider == a.Brain.Provider && f.Model == a.Brain.Model {
			v.errf(diagnostic.CodeFallbackSameAsPrimary,
				fmt.Sprintf("agents.%d.brain.fallback", i),
				"fallback is identical to the primary brain (%s/%s); use a different provider or model",
				f.Provider, f.Model)
		}
	}
}

func isLocalProvider(p string) bool {
	if _, ok := schema.LocalProviders[schema.Provider(p)]; ok {
		return true
	}
	return false
}

func hasAuth(b schema.Brain) bool {
	if b.ProviderID != "" {
		return true
	}
	if c, ok := b.Credential.(string); ok && c != "" {
		return true
	}
	if c, ok := b.Credential.(map[string]any); ok && len(c) > 0 {
		return true
	}
	if v, ok := b.Config["api_key"]; ok {
		if s, isStr := v.(string); isStr && s != "" {
			return true
		}
	}
	if v, ok := b.Config["base_url"]; ok {
		if s, isStr := v.(string); isStr && (containsLocalhost(s) || s == "claude-code") {
			return true
		}
	}
	return false
}

func containsLocalhost(s string) bool {
	for _, sub := range []string{"localhost", "127.0.0.1", "::1"} {
		if indexSubstring(s, sub) >= 0 {
			return true
		}
	}
	return false
}

func indexSubstring(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
