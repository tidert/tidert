package server

import (
	"context"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

type capturingDispatcher struct{ got agentrun.ToolInvocation }

func (c *capturingDispatcher) Dispatch(_ context.Context, call agentrun.ToolInvocation) agentrun.ToolOutcome {
	c.got = call
	return agentrun.ToolOutcome{Status: "completed"}
}

func TestHookToolCall_RunsAsTheSessionThatFiredIt(t *testing.T) {
	d := &capturingDispatcher{}
	ctx := tool.WithIdentity(context.Background(), tool.Identity{AppID: "fluxrt-craft", SessionID: "task-sess", UserID: "alice", AgentID: "main"})
	if _, err := (dispatchCaller{d: d}).Call(ctx, "preview.inspect", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if d.got.AppID != "fluxrt-craft" || d.got.SessionID != "task-sess" || d.got.UserID != "alice" {
		t.Fatalf("a hook's tool call carries the session it fired in: %+v", d.got)
	}
}

func TestBackgroundSession_MemberSessionsAndAppLabelledOnesHaveNobodyWatching(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	h := newTeamsTestHarness(t)
	d := h.daemon
	if err := d.gdb.Create(&models.ChannelMemberSession{ChannelSession: "chan", Handle: "sam", Principal: "alice", MemberApp: "fluxrt-craft", MemberSession: "member-sess"}).Error; err != nil {
		t.Fatal(err)
	}
	saved := sessionLabels
	t.Cleanup(func() { sessionLabels = saved })
	sessionLabels = sessionLabelHooks{Background: func(_ *Daemon, root string) bool { return root == "app-sess" }}
	if !d.isBackgroundSession("fluxrt-craft", "member-sess") {
		t.Fatal("a channel member's session runs in the background")
	}
	if !d.isBackgroundSession("fluxrt-craft", "app-sess") {
		t.Fatal("a session an app labels as background runs in the background")
	}
	if d.isBackgroundSession("fluxrt-craft", "chat-sess") {
		t.Fatal("a regular chat session is watched by its person")
	}
}
