package bash

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

// This suite hardens the bash module against the failure that motivated it: a
// syntactically INCOMPLETE command (an unterminated here-document, quote, or
// block) used to be forwarded to the persistent session shell, where bash
// blocked reading stdin for the missing delimiter — swallowing the
// end-of-command marker and every LATER command sent to that same shell. The
// whole session hung until the 900s timeout killed it.
//
// Two invariants are tested here, and both must hold on Linux, macOS AND
// Windows (the guard is pure parsing, so it behaves identically everywhere):
//   1. Genuinely incomplete input is rejected instantly with a clear message.
//   2. No valid command is EVER wrongly rejected (zero false negatives) — the
//      whole point of gating strictly on syntax.IsIncomplete.

// ── 1. Incomplete input MUST be rejected (cross-platform, pure parse) ────────

func TestGuard_IncompleteSyntaxRejected(t *testing.T) {
	cases := map[string]string{
		"unterminated single-quote heredoc": "cat > out.py << 'PY'\nprint(1)\n",
		"unterminated bare heredoc":         "cat << EOF\nhello\n",
		"the real mangled report heredoc":   "cat > /tmp/build_report.py << 'PY'\nfrom docx import Document\ndoc = Document()",
		"open double quote":                 `echo "never closed`,
		"open single quote":                 `echo 'never closed`,
		"open command substitution":         "echo $(echo hi",
		"open backtick substitution":        "echo `echo hi",
		"open if block":                     "if true; then echo hi",
		"open for loop":                     "for i in 1 2 3; do echo $i",
		"open while loop":                   "while true; do echo x",
		"open case":                         "case $x in a) echo a",
		"open array literal":                "arr=(1 2 3",
		"open brace group":                  "{ echo hi",
		"open arithmetic":                   "echo $(( 1 + ",
		"trailing pipe (needs more)":        "echo hi |",
		"trailing &&":                       "echo hi &&",
	}
	for name, cmd := range cases {
		t.Run(name, func(t *testing.T) {
			err := checkCommand(cmd)
			if err == nil {
				t.Fatalf("incomplete command was NOT rejected: %q", cmd)
			}
			if !strings.Contains(err.Error(), "incomplete shell syntax") {
				t.Fatalf("rejected, but not with the incomplete-syntax message: %v", err)
			}
		})
	}
}

// ── 2. Valid complex commands must NEVER be rejected (no false negatives) ────

// The set an agent actually emits: heredocs WITH their delimiter, pipelines,
// redirections, nested quoting/substitution, arrays, loops, conditionals,
// process substitution, parameter expansion. If mvdan/sh ever flags one of
// these as "incomplete" the guard would wrongly refuse a working command — the
// exact false negative the user forbade. This table is the tripwire for that.
func TestGuard_ValidComplexCommandsNeverRejected(t *testing.T) {
	valid := []string{
		// here-documents, properly closed
		"python3 << 'PY'\nprint(2 + 2)\nPY",
		"node << 'JS'\nconsole.log(1)\nJS",
		"cat > out.txt << 'EOF'\nline one\nline two\nEOF",
		"X=world\ncat << EOF\nhello $X\nEOF",
		"psql -U postgres << 'SQL'\nSELECT version();\nSQL",
		"cat <<-'TAB'\n\tindented\n\tTAB",
		// two heredocs on one line
		"diff <(echo a) <(echo b) || true",
		// pipelines + redirections
		"printf 'a\\nb\\nc\\n' | grep b | wc -l",
		"{ echo out; echo err 1>&2; } 2>&1 | sort",
		"ls -la 2>/dev/null | head -5 || true",
		"echo hi > f.txt && cat f.txt && rm f.txt",
		// quoting & substitution
		`echo "$(echo "$(echo deep)")"`,
		`echo "a 'b' c" 'd "e" f'`,
		`cd "my project" && npm run build`,
		"grep -rn 'func.*Handler' . --include='*.go' | head",
		// arrays, loops, conditionals, arithmetic
		`arr=(1 2 3); s=0; for x in "${arr[@]}"; do s=$((s+x)); done; echo $s`,
		"[[ -d /tmp ]] && echo yes || echo no",
		"if command -v git >/dev/null 2>&1; then git status; else echo none; fi",
		"case \"$1\" in a) echo A ;; *) echo other ;; esac",
		"for f in *.txt; do echo \"$f\"; done",
		// parameter expansion & chaining
		`echo "${HOME:-/root}/bin"`,
		"true && echo a; false || echo b",
		"export PATH=\"$PATH:/opt/bin\" && which node || true",
		// realistic multi-line build script
		"set -e\ncd \"$FLUXRT_WORKDIR\"\nnpm ci\nnpm run build\necho done",
		// a python heredoc that WRITES a docx (the real workload), closed
		"python3 << 'PY'\nfrom pathlib import Path\nPath('x.txt').write_text('ok')\nprint('wrote')\nPY",
	}
	for _, cmd := range valid {
		if err := checkCommand(cmd); err != nil {
			// Only an incomplete-rejection is a false negative. Any other guard
			// verdict (e.g. a destructive-pattern refusal) is out of scope here.
			if strings.Contains(err.Error(), "incomplete shell syntax") {
				t.Fatalf("FALSE NEGATIVE — valid command wrongly rejected as incomplete:\n%q\nerr: %v", cmd, err)
			}
		}
	}
}

// ── 3. Complex commands actually EXECUTE end-to-end (needs bash) ─────────────

func TestModule_ComplexCommandsExecuteCleanly(t *testing.T) {
	m := testModule(t)
	type tc struct {
		name, cmd, want string
		needs           string // optional external binary; skip if absent
	}
	cases := []tc{
		{"arithmetic subshell", "echo $(( 6 * 7 ))", "42", ""},
		{"pipeline count", "printf 'a\\nb\\nc\\n' | grep -c .", "3", ""},
		{"nested substitution", `echo "$(echo "$(echo deep)")"`, "deep", ""},
		{"array sum loop", `arr=(1 2 3 4); s=0; for x in "${arr[@]}"; do s=$((s+x)); done; echo $s`, "10", ""},
		{"conditional", "[[ -d /tmp ]] && echo yes || echo no", "yes", ""},
		{"stderr merged then piped", "{ echo out; echo err 1>&2; } 2>&1 | wc -l | tr -d ' '", "2", ""},
		{"heredoc expansion", "V=world\ncat << EOF\nhi $V\nEOF", "hi world", ""},
		{"quoted heredoc no expansion", "cat << 'EOF'\nliteral $V\nEOF", "literal $V", ""},
		{"redirect roundtrip", "echo payload > rt.txt && cat rt.txt && rm rt.txt", "payload", ""},
		{"python heredoc", "python3 << 'PY'\nprint(2**10)\nPY", "1024", "python3"},
		{"node heredoc", "node << 'JS'\nconsole.log(3*3)\nJS", "9", "node"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.needs != "" {
				if _, err := exec.LookPath(c.needs); err != nil {
					t.Skipf("%s not available", c.needs)
				}
			}
			rr := invoke(t, m, "complex", c.cmd)
			if rr.TimedOut {
				t.Fatalf("command timed out (should never hang): %q", c.cmd)
			}
			if rr.ExitCode != 0 {
				t.Fatalf("exit=%d stderr=%q for %q", rr.ExitCode, rr.Stderr, c.cmd)
			}
			if strings.TrimSpace(rr.Stdout) != c.want {
				t.Fatalf("stdout=%q want %q for %q", rr.Stdout, c.want, c.cmd)
			}
		})
	}
}

// ── 4. THE regression: incomplete heredoc fails fast AND the session survives ─

// Before the fix this command hung for the full timeout and then left the
// persistent shell jammed inside the heredoc, so every LATER command in the
// same session hung too. Now it must fail immediately with a clear error, and
// the very next command in the SAME session must run normally.
func TestModule_IncompleteHeredoc_FailsFast_SessionSurvives(t *testing.T) {
	m := testModule(t)
	ctx := tool.WithIdentity(context.Background(), tool.Identity{AppID: "app", SessionID: "survivor"})

	// The mangled, never-closed heredoc from the field report.
	bad, _ := json.Marshal(runParams{Command: "cat > /tmp/build_report.py << 'PY'\nfrom docx import Document\ndoc = Document()"})

	start := time.Now()
	res, err := m.run(ctx, bad)
	if err != nil {
		t.Fatalf("run returned a transport error: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("incomplete heredoc took %s — it must fail FAST, not hang", elapsed)
	}
	if res.Success {
		t.Fatalf("incomplete heredoc was accepted: %+v", res.Data)
	}
	if !strings.Contains(res.Error, "incomplete shell syntax") {
		t.Fatalf("wrong rejection message: %q", res.Error)
	}

	// The session must NOT be bricked: a normal command right after runs fine.
	good := invoke(t, m, "survivor", "echo alive")
	if good.TimedOut {
		t.Fatal("session was bricked by the bad heredoc — next command hung")
	}
	if strings.TrimSpace(good.Stdout) != "alive" {
		t.Fatalf("session did not recover: exit=%d stdout=%q stderr=%q",
			good.ExitCode, good.Stdout, good.Stderr)
	}
}
