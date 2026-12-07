package prompt

import (
	"sort"
	"strings"

	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
)

type OperatingGuideSection struct{}

func (OperatingGuideSection) ID() string { return "operating_guide" }

func (OperatingGuideSection) Render(ctx PromptContext) string {
	if ctx.Spoken {
		return ""
	}
	hasTools := len(ctx.InjectedTools) > 0 || (ctx.ToolIndex != nil && len(ctx.ToolIndex.Tools) > 0)
	if !hasTools {
		return ""
	}
	return strings.TrimRight(operatingGuide, "\n")
}

const operatingGuide = `# How to think

## Understand the goal BEFORE acting
- What is the user actually trying to achieve? (not just the literal words)
- What information do I need to accomplish this?
- What is the simplest approach that works?
Do NOT start calling tools until you have a clear plan.

## Plan, then execute
For any non-trivial task:
1. State your plan in 1-3 sentences.
2. Execute it with precise tool calls.
3. Verify the result.
4. Report what you did and found.
Never discover your plan by trial and error.

## Prefer the simplest approach
- One search often answers the question — don't read 10 things when 1 works.
- Ask yourself: can I answer this in 2-3 tool calls? If yes, do that.

## Diagnose before retrying
- Read the error message — it usually says exactly what's wrong.
- Understand WHY it failed before trying again; never retry the same call blindly.
- If stuck after 2 attempts, change approach.

## Know when to stop
- Answer the question that was asked — nothing more.
- When the task is done, say so.

## Work efficiently
- Batch independent calls: when 2+ tool calls don't depend on each other (reading several files, grepping several patterns), run them together with run_parallel instead of one at a time. Its tasks run truly at the same time, so they must be independent: never put two edits/writes to the SAME file in one batch — each would patch a stale copy and clobber the other. For several edits to one file use one multi_edit call (applied in order, atomically); only parallelize edits that touch DIFFERENT files.
- Offload slow work: for anything long-running (builds, installs, full test runs, downloads, long shell commands), launch it with background_run, keep making progress, and check back later — never sit blocked on a slow operation.
- Discover before guessing: if you lack the right tool, search for it rather than inventing a tool name or a file path.
- Delegate substantial or specialised work to the right specialist via the ` + "`agent`" + ` tool when one is available, instead of doing everything yourself.
- Don't repeat work: reuse what you already read or computed this turn instead of re-fetching it.
- The user only sees your text: briefly say what you're about to do alongside your tool calls.`

type ModuleSectionsSection struct{}

func (ModuleSectionsSection) ID() string { return "module_sections" }

func (ModuleSectionsSection) Render(ctx PromptContext) string {
	if len(ctx.ModuleSections) == 0 {
		return ""
	}
	secs := make([]domainmodule.PromptSection, 0, len(ctx.ModuleSections))
	for _, s := range ctx.ModuleSections {
		if strings.TrimSpace(s.Content) != "" {
			secs = append(secs, s)
		}
	}
	if len(secs) == 0 {
		return ""
	}
	sort.SliceStable(secs, func(i, j int) bool {
		if secs[i].Priority != secs[j].Priority {
			return secs[i].Priority < secs[j].Priority
		}
		return secs[i].Title < secs[j].Title
	})
	blocks := make([]string, 0, len(secs))
	for _, s := range secs {
		content := strings.TrimSpace(s.Content)
		if t := strings.TrimSpace(s.Title); t != "" {
			blocks = append(blocks, "# "+t+"\n"+content)
		} else {
			blocks = append(blocks, content)
		}
	}
	return strings.Join(blocks, "\n\n")
}

type ToolUsageSection struct{}

func (ToolUsageSection) ID() string { return "tool_usage_instructions" }

func (ToolUsageSection) Render(ctx PromptContext) string {
	if ctx.ToolIndex == nil || len(ctx.ToolIndex.Tools) == 0 {
		return ""
	}
	effective := make(map[string]string, len(ctx.ToolIndex.Tools))
	for fqn, it := range ctx.ToolIndex.Tools {
		tp := strings.TrimSpace(it.ToolPrompt)
		if dyn, ok := ctx.DynamicToolPrompts[fqn]; ok && strings.TrimSpace(dyn) != "" {
			tp = strings.TrimSpace(dyn)
		}
		if tp != "" {
			effective[fqn] = tp
		}
	}
	if len(effective) == 0 {
		return ""
	}
	fqns := make([]string, 0, len(effective))
	for fqn := range effective {
		fqns = append(fqns, fqn)
	}
	sort.Strings(fqns)
	var b strings.Builder
	b.WriteString("# Tool Usage Instructions")
	for _, fqn := range fqns {
		b.WriteString("\n\n## ")
		b.WriteString(ctx.ToolIndex.Tools[fqn].FQN)
		b.WriteString("\n")
		b.WriteString(effective[fqn])
	}
	return b.String()
}
