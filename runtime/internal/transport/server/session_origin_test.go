package server

import (
	"context"
	"strings"
	"testing"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func TestSessionOrigins_DirectHistoryHidesChannelAndAppSessions(t *testing.T) {
	d := newChannelConnectorDaemon(t, nil)
	if err := d.gdb.AutoMigrate(&models.ChannelMemberSession{}); err != nil {
		t.Fatal(err)
	}
	saved := sessionLabels
	t.Cleanup(func() { sessionLabels = saved })
	sessionLabels = sessionLabelHooks{Origins: func(_ *Daemon, _ context.Context, ids []string) map[string]string {
		return map[string]string{"app-run": "task"}
	}}
	ctx := context.Background()
	d.gdb.Create(&models.ChannelMemberSession{ChannelSession: "chan-1", Handle: "code", Principal: "alice", MemberApp: "code", MemberSession: "member-1"})

	in := []sessionSummary{{SessionID: "dm-1"}, {SessionID: "member-1"}, {SessionID: "app-run"}, {SessionID: "dm-2"}}
	d.markSessionOrigins(ctx, in)
	want := map[string]string{"dm-1": "", "member-1": "channel", "app-run": "task", "dm-2": ""}
	for _, s := range in {
		if s.Origin != want[s.SessionID] {
			t.Errorf("%s origin = %q, want %q", s.SessionID, s.Origin, want[s.SessionID])
		}
	}
	var direct []string
	for _, s := range onlyDirectSessions(in) {
		direct = append(direct, s.SessionID)
	}
	if got := strings.Join(direct, " "); got != "dm-1 dm-2" {
		t.Fatalf("direct = %s, want dm-1 dm-2", got)
	}
}
