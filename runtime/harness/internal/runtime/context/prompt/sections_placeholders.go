package prompt

import "strings"

type MemorySnapshotSection struct{}

func (MemorySnapshotSection) ID() string { return "memory_snapshot" }
func (MemorySnapshotSection) Render(ctx PromptContext) string {
	if ctx.Memory == nil {
		return ""
	}
	return RenderWorkingMemory(*ctx.Memory)
}

type MemoryInstructionsSection struct{}

func (MemoryInstructionsSection) ID() string { return "memory_instructions" }
func (MemoryInstructionsSection) Render(ctx PromptContext) string {
	if !ctx.MemoryEnabled {
		return ""
	}
	return memoryInstructions
}

type StructuralHintsSection struct{}

func (StructuralHintsSection) ID() string                    { return "structural_hints" }
func (StructuralHintsSection) Render(_ PromptContext) string { return "" }

type AgentPoolSection struct{}

func (AgentPoolSection) ID() string { return "agent_pool" }

func (AgentPoolSection) Render(ctx PromptContext) string {
	if len(ctx.Specialists) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Specialists available via the `agent` tool:\n")
	for _, s := range ctx.Specialists {
		b.WriteString("- ")
		b.WriteString(s.ID)
		if s.Specialty != "" {
			b.WriteString(" — ")
			b.WriteString(s.Specialty)
		}
		b.WriteString("\n")
		if s.Instructions != "" {
			b.WriteString("  When to delegate here: ")
			b.WriteString(s.Instructions)
			b.WriteString("\n")
		}
	}
	b.WriteString("\n  agent(agent=\"<specialist-id>\", task=\"<full instruction>\", wait=true)\n")
	b.WriteString("This spawns the sub-agent and returns its result in one call. execute_tool, run_parallel, and background_run do not spawn sub-agents - use `agent` directly, and never background_run to wait on an agent run.")
	return b.String()
}

type ChannelInfoSection struct{}

func (ChannelInfoSection) ID() string                    { return "channel_info" }
func (ChannelInfoSection) Render(_ PromptContext) string { return "" }
