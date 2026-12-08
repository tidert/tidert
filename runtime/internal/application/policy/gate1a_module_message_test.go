package policy

import (
	"strings"
	"testing"
)

func TestModuleDenial_NamesTheToolAndWhatToDo(t *testing.T) {
	unknown := moduleDenial(Invocation{Action: "connector_gmail_search_messages"})
	if !strings.Contains(unknown, `"connector_gmail_search_messages"`) || !strings.Contains(unknown, "do not call it again") || strings.Contains(unknown, "module  (") {
		t.Fatalf("an unknown tool is named with what to do: %q", unknown)
	}
	blocked := moduleDenial(Invocation{Module: "bash", Action: "run"})
	if !strings.Contains(blocked, `"bash.run"`) || !strings.Contains(blocked, `enable the "bash" module`) || !strings.Contains(blocked, "manifest") {
		t.Fatalf("a module the agent lacks tells the creator what to enable: %q", blocked)
	}
}
