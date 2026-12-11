package compiler_test

import (
	"strings"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/compiler/diagnostic"
)

func TestSubAgentSettings_AreTheDevelopersOwnAndChecked(t *testing.T) {
	if bag := compileModes(t, `  sub_agents:
    max_depth: 3
    max_parallel: 50
    max_runs: 10000
    run_timeout: 120
    run_max_tokens: 200000
`); len(bag.Errors()) != 0 {
		t.Fatalf("valid settings refused:\n%s", formatDiags(bag))
	}
	if bag := compileModes(t, `  sub_agents:
    max_depth: 0
`); len(bag.Errors()) != 0 {
		t.Fatalf("0 means no limit:\n%s", formatDiags(bag))
	}
	bag := compileModes(t, `  sub_agents:
    max_depth: -1
    max_parallel: -2
    max_runs: -3
    run_timeout: -4
    run_max_tokens: -5
`)
	n := 0
	for _, d := range bag.Errors() {
		for _, field := range []string{"max_depth", "max_parallel", "max_runs", "run_timeout", "run_max_tokens"} {
			if d.Code == diagnostic.CodeOutOfRange && strings.HasPrefix(d.Message, field+" must be") {
				n++
			}
		}
	}
	if n != 5 {
		t.Fatalf("each negative setting is an error naming its field, got %d:\n%s", n, formatDiags(bag))
	}
}
