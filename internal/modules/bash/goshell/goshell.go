package goshell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"
)

func Run(ctx context.Context, script, dir string, env []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if runtime.GOOS == "windows" {
		script = normalizeWinPaths(script)
	}
	prog, err := syntax.NewParser().Parse(strings.NewReader(script), "")
	if err != nil {
		return 2, err
	}

	runner, err := interp.New(
		interp.Dir(dir),
		interp.Env(expand.ListEnviron(withBusybox(env)...)),
		interp.StdIO(stdin, syncWriter(stdout), syncWriter(stderr)),
		interp.ExecHandler(treeKillExec),
	)
	if err != nil {
		return 1, err
	}
	runErr := runner.Run(ctx, prog)
	if runErr == nil {
		return 0, nil
	}
	var status interp.ExitStatus
	if errors.As(runErr, &status) {
		return int(status), nil
	}
	return 1, runErr
}

func treeKillExec(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	path, err := interp.LookPathDir(hc.Dir, hc.Env, args[0])
	if err != nil {
		fmt.Fprintln(hc.Stderr, err)
		return interp.ExitStatus(127)
	}
	cmd := exec.Cmd{
		Path:   path,
		Args:   args,
		Env:    execEnv(hc.Env),
		Dir:    hc.Dir,
		Stdin:  hc.Stdin,
		Stdout: hc.Stdout,
		Stderr: hc.Stderr,
	}
	setProcGroup(&cmd)

	if err = cmd.Start(); err == nil {
		pid := cmd.Process.Pid
		stop := context.AfterFunc(ctx, func() { killProcTree(pid) })
		defer stop()
		err = cmd.Wait()
	}

	switch e := err.(type) {
	case *exec.ExitError:
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return interp.ExitStatus(e.ExitCode())
	case *exec.Error:
		fmt.Fprintf(hc.Stderr, "%v\n", e)
		return interp.ExitStatus(127)
	default:
		return err
	}
}

func execEnv(env expand.Environ) []string {
	list := make([]string, 0, 64)
	env.Each(func(name string, vr expand.Variable) bool {
		if vr.Exported && vr.Kind == expand.String {
			list = append(list, name+"="+vr.String())
		}
		return true
	})
	return list
}

func normalizeWinPaths(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	r := []rune(s)
	var b strings.Builder
	b.Grow(len(s))
	var quote rune
	for i := 0; i < len(r); i++ {
		c := r[i]
		if quote != 0 {
			b.WriteRune(c)
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
			b.WriteRune(c)
		case '\\':
			if i+1 < len(r) && isPathChar(r[i+1]) {
				b.WriteByte('/')
			} else {
				b.WriteRune(c)
			}
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}

func isPathChar(c rune) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	switch c {
	case '.', '-', '_', '~', '\\', '/':
		return true
	}
	return false
}

func TrailingBackground(script string) bool {
	prog, err := syntax.NewParser().Parse(strings.NewReader(script), "")
	if err != nil || prog == nil || len(prog.Stmts) == 0 {
		return false
	}
	return prog.Stmts[len(prog.Stmts)-1].Background
}

func HasBusybox() bool { return busyboxDir() != "" }

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func syncWriter(w io.Writer) io.Writer {
	if w == nil {
		return nil
	}
	return &lockedWriter{w: w}
}

func withBusybox(env []string) []string {
	dir := busyboxDir()
	if dir == "" {
		return env
	}
	out := make([]string, 0, len(env)+2)
	pathSet, globSet := false, false
	for _, kv := range env {
		if i := strings.IndexByte(kv, '='); i > 0 {
			switch {
			case strings.EqualFold(kv[:i], "PATH"):
				out = append(out, "PATH="+dir+string(os.PathListSeparator)+kv[i+1:])
				pathSet = true
				continue
			case kv[:i] == "BB_GLOBBING":
				out = append(out, "BB_GLOBBING=0")
				globSet = true
				continue
			}
		}
		out = append(out, kv)
	}
	if !pathSet {
		out = append(out, "PATH="+dir)
	}
	if !globSet {
		out = append(out, "BB_GLOBBING=0")
	}
	return out
}
