package prompt

import (
	"fmt"
	"regexp"
	"strings"
)

var directiveTag = regexp.MustCompile(`(?i)<(\s*/?\s*tide-)`)

func neutralizeDirectives(s string) string {
	if !strings.Contains(strings.ToLower(s), "tide-") {
		return s
	}
	return directiveTag.ReplaceAllString(s, "&lt;$1")
}

type WorkingMemoryView struct {
	Goal            string
	Todos           []TodoLine
	Facts           []string
	CurrentQuestion string
	NeedsGoal       bool
}

type TodoLine struct {
	ID     string
	Text   string
	Status string
}

func (wm WorkingMemoryView) empty() bool {
	return wm.Goal == "" && len(wm.Todos) == 0 && len(wm.Facts) == 0 && wm.CurrentQuestion == "" && !wm.NeedsGoal
}

const (
	memoryFactsShown       = 36
	memoryPinnedEarlyFacts = 10
	memoryWorkLogShown     = 30
)

func RenderWorkingMemory(wm WorkingMemoryView) string {
	if wm.empty() {
		return ""
	}
	var b strings.Builder
	b.WriteString("Working memory (durable — survives compaction and resume):")
	if wm.CurrentQuestion != "" {
		b.WriteString("\nCurrent question to answer: ")
		b.WriteString(neutralizeDirectives(wm.CurrentQuestion))
	}
	if wm.NeedsGoal {
		b.WriteString("\n\n<tide-directive type=\"goal\" severity=\"high\">" +
			"You have active tasks but no goal set. Call memory.set_goal NOW with a one-sentence description of what you are trying to achieve. Do this before any other action." +
			"</tide-directive>")
	}
	if wm.Goal != "" {
		b.WriteString("\nGoal: ")
		b.WriteString(neutralizeDirectives(wm.Goal))
	}
	if len(wm.Todos) > 0 {
		done := 0
		for _, t := range wm.Todos {
			if todoDone(t.Status) {
				done++
			}
		}
		fmt.Fprintf(&b, "\nTasks (%d/%d done):", done, len(wm.Todos))
		nextShown := false
		for _, t := range wm.Todos {
			line := fmt.Sprintf("\n  %s [%s] %s", todoMark(t.Status), t.ID, neutralizeDirectives(t.Text))
			if todoPending(t.Status) && !nextShown {
				line += "  <- next"
				nextShown = true
			}
			b.WriteString(line)
		}
	}
	var autoFacts, keyFacts []string
	for _, f := range wm.Facts {
		if strings.HasPrefix(f, "[") {
			autoFacts = append(autoFacts, f)
		} else {
			keyFacts = append(keyFacts, f)
		}
	}
	if len(autoFacts) > 0 {
		b.WriteString("\nWork log (auto-tracked — never lost to compaction):")
		start := 0
		if len(autoFacts) > memoryWorkLogShown {
			start = len(autoFacts) - memoryWorkLogShown
		}
		for _, f := range autoFacts[start:] {
			b.WriteString("\n  - ")
			b.WriteString(neutralizeDirectives(f))
		}
	}
	if len(keyFacts) > 0 {
		b.WriteString("\nKey facts:")
		if len(keyFacts) <= memoryFactsShown {
			for _, f := range keyFacts {
				b.WriteString("\n  - ")
				b.WriteString(neutralizeDirectives(f))
			}
		} else {
			for _, f := range keyFacts[:memoryPinnedEarlyFacts] {
				b.WriteString("\n  - ")
				b.WriteString(neutralizeDirectives(f))
			}
			tailStart := len(keyFacts) - (memoryFactsShown - memoryPinnedEarlyFacts)
			for _, f := range keyFacts[tailStart:] {
				b.WriteString("\n  - ")
				b.WriteString(neutralizeDirectives(f))
			}
		}
	}
	return b.String()
}

const memoryInstructions = `## Working memory & task plan
You have a durable working memory (shown above) that survives context compaction and session resume. Keep it current.

- memory.set_goal(goal="...") — set the one-line session objective as soon as the user's intent is clear.
- memory.remember(content="...") — store a durable fact you'll need later (a key finding, an exact command, a path, a decision). Survives compaction; secrets are auto-redacted.

### Plan with tasks — this is baseline reliability, not app-specific
memory.task_create / memory.task_update are your plan and your progress tracker. This is about finishing what you start, not about how any particular app wants its work organized — that part is the app's own system_prompt to say.

CREATE tasks when (do it every time):
- the request needs MORE THAN TWO distinct steps, OR spans multiple files/areas, OR has phases (investigate → change → verify).
- Lay out the WHOLE plan as a batch (call task_create ≥2 times) UP FRONT, BEFORE acting. One task per concrete, verifiable step — specific ("add the /login route", "wire auth middleware", "add a login test"), never vague ("fix the app").

DON'T create tasks when:
- it's a single trivial step, a question, an explanation, or a one-line change. Never make a task per question or wrap obvious one-shot work in ceremony — a one-item list is noise.

EXECUTE the plan — follow it, don't drift:
- Keep EXACTLY ONE task in_progress at a time: task_update(status="in_progress") the moment you start it.
- The INSTANT a step is done, task_update(status="completed"). Update in real time — never batch updates, never mark done before it truly is.
- Do the tasks in order. Discover a new required step → task_create it. A task became unnecessary → complete/blocked it with a note. Keep the list matching reality.
- A step that can't proceed (missing input, failure) → task_update(status="blocked") and say why.

FINISH the plan before you stop:
- Do NOT end your turn while any task is still pending or in_progress — that means the work isn't done. Re-read the list, finish every remaining task, then stop. Every task must end completed (or blocked with a reason). The runtime reads in_progress tasks to resume an interrupted turn, so honest, up-to-date statuses are mandatory.`

func todoDone(s string) bool    { return s == "done" || s == "completed" }
func todoPending(s string) bool { return s == "" || s == "pending" }

func todoMark(s string) string {
	switch s {
	case "done", "completed":
		return "[x]"
	case "in_progress":
		return "[~]"
	case "blocked":
		return "[!]"
	default:
		return "[ ]"
	}
}
