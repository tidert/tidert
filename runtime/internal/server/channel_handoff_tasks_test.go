package server

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func TestMemberHandedOff_ATeammateGivenATaskIsNotWokenAgainByTheAnnouncement(t *testing.T) {
	ch := &schema.ChannelBlock{Members: []schema.ChannelMember{
		{Handle: "dan", AppID: "fluxrt-slides", Identity: "daniel"},
		{Handle: "lina", AppID: "fluxrt-research"},
	}}
	if !isTaskCreateTool("tasks__create") || !isTaskCreateTool("tasks.create") || isTaskCreateTool("tasks.get") {
		t.Fatal("only the task creation tool counts")
	}
	for _, key := range []string{"dan", "daniel", "fluxrt-slides"} {
		if !memberHandedOff(ch, "dan", map[string]bool{key: true}) {
			t.Fatalf("a task assigned as %q hands the work to dan", key)
		}
	}
	if memberHandedOff(ch, "lina", map[string]bool{"dan": true}) {
		t.Fatal("a teammate without a new task is still woken by a mention")
	}
	if memberHandedOff(ch, "dan", nil) {
		t.Fatal("no task created, the mention wakes as usual")
	}
}
