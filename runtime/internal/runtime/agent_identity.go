package runtime

import (
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func resolveAgent(def *schema.AppDefinition, agentID string) *schema.Agent {
	if agentID != "" {
		for i := range def.Agents {
			if def.Agents[i].ID == agentID {
				return &def.Agents[i]
			}
		}
		return nil
	}
	if def.Runtime != nil && def.Runtime.EntryAgent != "" {
		for i := range def.Agents {
			if def.Agents[i].ID == def.Runtime.EntryAgent {
				return &def.Agents[i]
			}
		}
	}
	if len(def.Agents) == 0 {
		return nil
	}
	return &def.Agents[0]
}

func applyEntryAgent(def *schema.AppDefinition, current *schema.Agent, explicitID, sessionEntry string) *schema.Agent {
	if explicitID != "" || sessionEntry == "" {
		return current
	}
	if a := resolveAgent(def, sessionEntry); a != nil {
		return a
	}
	return current
}

func agentRunID(runID, logicalID string) string {
	if runID != "" {
		return runID
	}
	return logicalID
}
