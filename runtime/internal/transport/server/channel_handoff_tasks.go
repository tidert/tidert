package server

import (
	"strings"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
)

func isTaskCreateTool(name string) bool {
	n := strings.ToLower(strings.ReplaceAll(name, "__", "."))
	return n == "tasks.create"
}

func (d *Daemon) tasksAssignedSince(memberSession string, since uint64) map[string]bool {
	if d.sessionStore == nil {
		return nil
	}
	st, err := d.sessionStore.State(memberSession)
	if err != nil || st == nil {
		return nil
	}
	st.RLock()
	defer st.RUnlock()
	out := map[string]bool{}
	for _, tc := range st.ToolCalls {
		if tc == nil || tc.Status != "completed" || tc.Error != "" || tc.CompletedSeq <= since || !isTaskCreateTool(tc.Name) {
			continue
		}
		if a, _ := tc.Arguments["assignee"].(string); strings.TrimSpace(a) != "" {
			out[strings.ToLower(strings.TrimPrefix(strings.TrimSpace(a), "@"))] = true
		}
	}
	return out
}

func memberHandedOff(ch *schema.ChannelBlock, handle string, handedOff map[string]bool) bool {
	if len(handedOff) == 0 || ch == nil {
		return false
	}
	for i := range ch.Members {
		m := ch.Members[i]
		if m.Handle != handle {
			continue
		}
		for _, k := range []string{m.Handle, m.Identity, m.AppID} {
			if k != "" && handedOff[strings.ToLower(k)] {
				return true
			}
		}
	}
	return false
}
