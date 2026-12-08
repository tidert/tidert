package bash

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

func TestDetached_InputWinsOverIdlePipe(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	pr, pw := io.Pipe()
	defer pw.Close()
	ctx := tool.WithStdinPipe(context.Background(), pr)
	start := time.Now()
	res, rerr := runDetached(ctx, "bash", bash, "cat", "", os.Environ(), 65536, "Alex", 3*time.Second, 0, nil)
	el := time.Since(start)
	t.Logf("elapsed=%v stdout=%q timedOut=%v err=%v", el, res.Stdout, res.TimedOut, rerr)
	if el > 2*time.Second || res.TimedOut {
		t.Fatalf("DEADLOCK: input ignored / pipe not EOF'd (%v)", el)
	}
	if !strings.Contains(res.Stdout, "Alex") {
		t.Fatalf("input not delivered when a pipe is present: %q", res.Stdout)
	}
}
