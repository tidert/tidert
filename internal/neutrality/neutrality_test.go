package neutrality

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var hostNames = map[string]bool{
	"d905fabdeed1efa45f10629422300c0dce65ce12c286e95db8563bd01fd891b9": true,
	"19e09cae26e3ec64e3d1690998b210d8b0f7f685f3843f41ce87eeed84c65599": true,
}

var word = regexp.MustCompile(`[a-z0-9]+`)

func hostNameIn(text string) string {
	for _, w := range word.FindAllString(strings.ToLower(text), -1) {
		sum := sha256.Sum256([]byte(w))
		if hostNames[hex.EncodeToString(sum[:])] {
			return w
		}
	}
	return ""
}

func repoRoot(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Skip("not a git checkout")
	}
	return strings.TrimSpace(string(out))
}

func TestNoHostNameInTheRuntime(t *testing.T) {
	root := repoRoot(t)
	out, err := exec.Command("git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
		if strings.Contains(path, "tokenizer") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, path))
		if err != nil || len(data) > 2<<20 || bytes.IndexByte(data, 0) >= 0 {
			continue
		}
		if name := hostNameIn(path + "\n" + string(data)); name != "" {
			t.Errorf("%s names a host application (%q): the runtime stays neutral", path, name)
		}
	}
}

func TestNoHostNameInTheHistory(t *testing.T) {
	root := repoRoot(t)
	out, err := exec.Command("git", "-C", root, "log", "--format=%H %s%n%b").Output()
	if err != nil {
		t.Skip("no history")
	}
	for _, line := range strings.Split(string(out), "\n") {
		if name := hostNameIn(line); name != "" {
			t.Errorf("commit message names a host application (%q): %.60s", name, line)
		}
	}
}

func TestHostNameDetection(t *testing.T) {
	if hostNameIn("mcp_acme__get_order with a booking") != "" {
		t.Error("a neutral line was flagged")
	}
	sum := sha256.Sum256([]byte("acme"))
	hostNames[hex.EncodeToString(sum[:])] = true
	defer delete(hostNames, hex.EncodeToString(sum[:]))
	if hostNameIn("mcp_acme__get_order") != "acme" {
		t.Error("a host name inside a tool name was missed")
	}
}
