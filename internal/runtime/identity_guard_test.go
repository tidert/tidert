package runtime

import (
	"context"
	"strings"
	"testing"
)

func TestEnforceGate_TheOwnersRulesForAnAgentComeFirst(t *testing.T) {
	e := wdTestEngine()
	app := wdActiveApp()
	e.IdentityGuard = func(sessionID, module, action string, args map[string]any) (string, string) {
		if sessionID == "as-clara" && module == "filesystem" {
			return "deny", "filesystem.read is not allowed for this agent"
		}
		return "", ""
	}
	args := map[string]any{"path": "a.txt"}
	out := e.enforceGate(context.Background(), "as-clara", "a", "u", "c", app, nil, "filesystem.read", "call-1", args, nil, nil)
	if out == nil || !strings.Contains(out.Error, "owner's rules") {
		t.Fatalf("a call the owner forbade for this agent never runs, even when the app grants it: %+v", out)
	}
	if out := e.enforceGate(context.Background(), "other", "a", "u", "c", app, nil, "filesystem.read", "call-1", args, nil, nil); out != nil {
		t.Fatalf("another agent keeps the app's own policy: %+v", out)
	}
}
