package meta

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

type MemoryWriter interface {
	SetGoal(ctx context.Context, sessionID, appID, userID, goal string) error
	Remember(ctx context.Context, sessionID, appID, userID, content string) (id string, deduped bool, err error)
	TaskCreate(ctx context.Context, sessionID, appID, userID, subject, description string) (id, content string, todos []sessionstore.Todo, err error)
	TaskUpdate(ctx context.Context, sessionID, appID, userID, taskID, status string) (todos []sessionstore.Todo, err error)
}

func (m *MetaDispatcher) handleSetGoal(ctx context.Context, call runtime.ToolInvocation) runtime.ToolOutcome {
	if m.Memory == nil {
		return errored("memory not wired (no MemoryWriter)")
	}
	goal := firstString(call.Args, "goal")
	if goal == "" {
		return errored("set_goal: 'goal' is required")
	}
	if err := m.Memory.SetGoal(ctx, call.SessionID, call.AppID, call.UserID, goal); err != nil {
		return errored("set_goal: " + err.Error())
	}
	return jsonOutcome(map[string]any{"goal": goal})
}

func (m *MetaDispatcher) handleRemember(ctx context.Context, call runtime.ToolInvocation) runtime.ToolOutcome {
	if m.Memory == nil {
		return errored("memory not wired (no MemoryWriter)")
	}
	content := firstString(call.Args, "content", "fact")
	if content == "" {
		return errored("remember: 'content' is required")
	}
	id, deduped, err := m.Memory.Remember(ctx, call.SessionID, call.AppID, call.UserID, content)
	if err != nil {
		return errored("remember: " + err.Error())
	}
	out := map[string]any{"id": id, "stored": !deduped}
	if deduped {
		out["note"] = "already remembered (no-op)"
	}
	return jsonOutcome(out)
}

func (m *MetaDispatcher) handleTaskCreate(ctx context.Context, call runtime.ToolInvocation) runtime.ToolOutcome {
	if m.Memory == nil {
		return errored("memory not wired (no MemoryWriter)")
	}
	subject := firstString(call.Args, "subject", "content")
	if subject == "" {
		return errored("task_create: 'subject' is required")
	}
	description, _ := call.Args["description"].(string)
	id, content, todos, err := m.Memory.TaskCreate(ctx, call.SessionID, call.AppID, call.UserID, subject, description)
	if err != nil {
		return errored("task_create: " + err.Error())
	}
	ack := fmt.Sprintf("Created %s (pending): %s", id, content)
	return textOutcome(ack + "\n\n" + planContext(todos))
}

func (m *MetaDispatcher) handleTaskUpdate(ctx context.Context, call runtime.ToolInvocation) runtime.ToolOutcome {
	if m.Memory == nil {
		return errored("memory not wired (no MemoryWriter)")
	}
	taskID := firstString(call.Args, "task_id", "taskId")
	status := firstString(call.Args, "status")
	if taskID == "" || status == "" {
		return errored("task_update: 'task_id' and 'status' are required")
	}
	todos, err := m.Memory.TaskUpdate(ctx, call.SessionID, call.AppID, call.UserID, taskID, status)
	if err != nil {
		return errored("task_update: " + err.Error())
	}
	ack := fmt.Sprintf("%s → %s.", taskID, statusLabel(status))
	return textOutcome(ack + "\n\n" + planContext(todos))
}

func textOutcome(s string) runtime.ToolOutcome {
	return runtime.ToolOutcome{
		Status: "completed",
		Parts:  []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: s}},
	}
}

func statusLabel(s string) string {
	if strings.TrimSpace(s) == "" {
		return "pending"
	}
	return s
}

func planContext(todos []sessionstore.Todo) string {
	if len(todos) == 0 {
		return "No tasks in the plan yet."
	}
	done, inProgress := 0, 0
	var firstInProgress, firstPending *sessionstore.Todo
	var remaining []string
	for i := range todos {
		t := &todos[i]
		switch t.Status {
		case "completed", "done", "ok", "success":
			done++
			continue
		case "in_progress", "running", "active":
			inProgress++
			if firstInProgress == nil {
				firstInProgress = t
			}
		case "pending", "":
			if firstPending == nil {
				firstPending = t
			}
		}
		remaining = append(remaining, "  • "+t.ID+" ["+statusLabel(t.Status)+"] "+t.Text)
	}
	total := len(todos)
	if len(remaining) == 0 {
		return fmt.Sprintf("Plan: %d/%d done. Every task is complete — you can finish the turn.", done, total)
	}
	next := firstInProgress
	if next == nil {
		next = firstPending
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Plan: %d/%d done.", done, total)
	if next != nil {
		fmt.Fprintf(&b, "\nNext → %s: %s", next.ID, next.Text)
	}
	b.WriteString("\nRemaining:\n" + strings.Join(remaining, "\n"))
	switch {
	case inProgress > 1:
		b.WriteString("\nYou have " + strconv.Itoa(inProgress) + " tasks in_progress — keep exactly ONE in flight.")
	case inProgress == 0 && firstPending != nil:
		b.WriteString("\nNothing is in_progress — mark " + firstPending.ID + " in_progress before working it.")
	}
	b.WriteString("\nMark each task completed the instant it's truly done; don't end your turn while any task is still open.")
	return b.String()
}
