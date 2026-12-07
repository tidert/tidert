package module

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func cmdParams(command string) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"command": command})
	return b
}

// A blocked command must be refused, and the refusal must tell the agent NOT to
// retry — the message is the only thing that stops the "keep re-running a
// forbidden command" loop users hit (e.g. docker-compose in the cloud sandbox).
func TestBlockedCommands_RefusesAndTellsAgentNotToRetry(t *testing.T) {
	e := blockedCommandsEnforcer{}
	blocked := []string{"docker", "docker-compose", "systemctl", "service", "sudo"}

	err := e.Check(context.Background(), "bash", "run", cmdParams("docker-compose up"), blocked)
	if err == nil {
		t.Fatal("docker-compose must be refused by blocked_commands")
	}
	msg := err.Error()
	if !strings.Contains(strings.ToLower(msg), "do not retry") {
		t.Errorf("blocked-command error must tell the agent not to retry; got: %q", msg)
	}
	if !strings.Contains(msg, "docker-compose") {
		t.Errorf("error should name the offending command; got: %q", msg)
	}

	// An unlisted command passes untouched.
	if err := e.Check(context.Background(), "bash", "run", cmdParams("npm run build"), blocked); err != nil {
		t.Errorf("npm must NOT be blocked; got: %v", err)
	}
}

// An allowlist violation must also be non-retryable and list what IS allowed.
func TestAllowedCommands_RefusesWithListAndNoRetry(t *testing.T) {
	e := allowedCommandsEnforcer{}
	allowed := []string{"npm"}

	err := e.Check(context.Background(), "bash", "run", cmdParams("docker-compose up"), allowed)
	if err == nil {
		t.Fatal("a command outside the allowlist must be refused")
	}
	msg := err.Error()
	if !strings.Contains(strings.ToLower(msg), "do not retry") {
		t.Errorf("allowlist error must tell the agent not to retry; got: %q", msg)
	}
	if !strings.Contains(msg, "npm") {
		t.Errorf("allowlist error should name the allowed commands; got: %q", msg)
	}

	// An allowed command passes.
	if err := e.Check(context.Background(), "bash", "run", cmdParams("npm ci"), allowed); err != nil {
		t.Errorf("npm must be allowed; got: %v", err)
	}
	// Empty allowlist = no restriction.
	if err := e.Check(context.Background(), "bash", "run", cmdParams("anything"), []string{}); err != nil {
		t.Errorf("empty allowlist must impose no restriction; got: %v", err)
	}
}
