package goshell

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCancel_ReapsGrandchild(t *testing.T) {
	if busyboxOrShell(t) == "" {
		t.Skip("no sh available")
	}
	dir := t.TempDir()
	hb := filepath.Join(dir, "hb.txt")
	fwd := strings.ReplaceAll(hb, "\\", "/")

	script := fmt.Sprintf(
		`sh -c '(i=0; while [ $i -lt 50 ]; do echo x >> "%s"; sleep 0.2; i=$((i+1)); done) & wait'`, fwd)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(700 * time.Millisecond)
		cancel()
	}()

	var out, errb bytes.Buffer
	done := make(chan struct{})
	go func() {
		_, _ = Run(ctx, script, dir, os.Environ(), nil, &out, &errb)
		close(done)
	}()

	<-done
	sizeAtCancel := fileSize(hb)
	if sizeAtCancel == 0 {
		t.Fatalf("grandchild never wrote a heartbeat — test setup invalid (stderr=%q)", errb.String())
	}

	time.Sleep(1500 * time.Millisecond)
	grown := fileSize(hb) - sizeAtCancel
	if grown > 2 {
		t.Fatalf("grandchild ORPHANED: heartbeat grew %d bytes after cancel (tree not reaped)", grown)
	}
	t.Logf("tree reaped: %d bytes at cancel, +%d after 1.5s", sizeAtCancel, grown)
}

func fileSize(p string) int64 {
	fi, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return fi.Size()
}

func busyboxOrShell(t *testing.T) string {
	t.Helper()
	var out, errb bytes.Buffer
	code, _ := Run(context.Background(), `sh -c 'echo ok'`, t.TempDir(), os.Environ(), nil, &out, &errb)
	if code == 0 && strings.TrimSpace(out.String()) == "ok" {
		return "ok"
	}
	return ""
}
