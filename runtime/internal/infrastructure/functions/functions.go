// Package functions runs the TypeScript functions an app ships in its
// functions/ folder: each file is a tool for the app's agent (and later an
// endpoint for its screens and webhooks). The code runs under Bun, in the
// isolated sandbox, and reaches the platform (database) only through requests
// this package answers.
package functions

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/bash"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
)

//go:embed runner.js
var runnerJS []byte

// Dir is the folder of an app bundle that holds its functions.
const Dir = "functions"

const (
	defaultTimeout  = 30 * time.Second
	maxTimeout      = 5 * time.Minute
	describeTimeout = 20 * time.Second
	maxOutput       = 1 << 20
	maxLogs         = 200
)

var nameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)

// Spec is what a function declares: it becomes a tool of the app's agent.
type Spec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
	// Confirm: the end user approves each call before it runs.
	Confirm bool          `json:"confirm,omitempty"`
	Timeout time.Duration `json:"timeout,omitempty"`
	Heavy   bool          `json:"heavy,omitempty"`
	// Webhook: declared for an outside caller; never a tool of the agent.
	Webhook bool `json:"webhook,omitempty"`
	// Screen: the app's own screens may call it (for the end user in front of them).
	Screen bool `json:"screen,omitempty"`
	// ConfirmText: what the person approves, in their words (confirm: "…").
	ConfirmText string `json:"confirm_text,omitempty"`
	// NotAgent: not a tool of the agent (declared agent: false, or a webhook).
	NotAgent bool `json:"not_agent,omitempty"`
	// Error is set when the file cannot be loaded; the function is not offered.
	Error string `json:"error,omitempty"`
}

// Call is who runs a function, and what it may read.
type Call struct {
	AppID     string
	UserID    string
	SessionID string
	Secrets   map[string]string
	// Profile: what the platform knows of the person (email, name, provider,
	// claims) when they signed in to the app.
	Profile map[string]any
}

// Host answers what a function asks the platform for.
type Host interface {
	// DB runs one statement on the app's own database.
	DB(ctx context.Context, sql string, params []any) (any, error)
	// SetClaims replaces the labels of one of the app's signed-in accounts.
	SetClaims(ctx context.Context, userID string, claims map[string]any) error
	// Plan reads ("get") or changes ("set") the plan of one of the app's accounts.
	Plan(ctx context.Context, userID, op, plan string, until *time.Time) (any, error)
}

type LogLine struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

type Result struct {
	Output   any       `json:"output,omitempty"`
	Error    string    `json:"error,omitempty"`
	Logs     []LogLine `json:"logs,omitempty"`
	Duration int64     `json:"duration_ms"`
}

// Names lists the functions of an app (functions/<name>.ts or .js).
func Names(appDir string) []string {
	entries, err := os.ReadDir(filepath.Join(appDir, Dir))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := filepath.Ext(e.Name())
		if ext != ".ts" && ext != ".js" {
			continue
		}
		name := strings.TrimSuffix(e.Name(), ext)
		if strings.HasSuffix(name, ".d") || strings.HasPrefix(name, "_") || !nameRe.MatchString(name) {
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func fileOf(appDir, name string) (string, error) {
	if !nameRe.MatchString(name) {
		return "", fmt.Errorf("invalid function name %q", name)
	}
	for _, ext := range []string{".ts", ".js"} {
		p := filepath.Join(appDir, Dir, name+ext)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p, nil
		}
	}
	return "", fmt.Errorf("no function %q in this app", name)
}

// Describe reads every function's declaration (description, parameters,
// confirm…), running each file in the sandbox without calling it.
func Describe(ctx context.Context, appDir string) []Spec {
	names := Names(appDir)
	out := make([]Spec, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		go func(i int, name string) {
			defer safego.Recover("functions.Describe")
			defer wg.Done()
			out[i] = describeOne(ctx, appDir, name)
		}(i, name)
	}
	wg.Wait()
	return out
}

func describeOne(ctx context.Context, appDir, name string) Spec {
	spec := Spec{Name: name}
	file, err := fileOf(appDir, name)
	if err != nil {
		spec.Error = err.Error()
		return spec
	}
	ctx, cancel := context.WithTimeout(ctx, describeTimeout)
	defer cancel()
	var decl struct {
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
		Confirm     bool           `json:"confirm"`
		Timeout     float64        `json:"timeout"`
		Heavy       bool           `json:"heavy"`
		Webhook     bool           `json:"webhook"`
		Screen      bool           `json:"screen"`
		Agent       *bool          `json:"agent"`
		ConfirmText string         `json:"confirm_text"`
	}
	res := execute(ctx, appDir, map[string]any{"mode": "describe", "file": file}, nil)
	if res.Error != "" {
		spec.Error = res.Error
		return spec
	}
	raw, _ := json.Marshal(res.Output)
	if err := json.Unmarshal(raw, &decl); err != nil {
		spec.Error = "unreadable declaration"
		return spec
	}
	spec.Description = decl.Description
	spec.Parameters = decl.Parameters
	spec.Confirm = decl.Confirm
	spec.Heavy = decl.Heavy
	spec.Webhook = decl.Webhook
	spec.Screen = decl.Screen
	spec.NotAgent = decl.Webhook || (decl.Agent != nil && !*decl.Agent)
	spec.ConfirmText = decl.ConfirmText
	if decl.Timeout > 0 {
		spec.Timeout = time.Duration(decl.Timeout * float64(time.Second))
	}
	return spec
}

// Run calls one function with args, as call says, answering its requests with host.
func Run(ctx context.Context, appDir, name string, args map[string]any, call Call, host Host, timeout time.Duration) Result {
	file, err := fileOf(appDir, name)
	if err != nil {
		return Result{Error: err.Error()}
	}
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	if timeout > maxTimeout {
		timeout = maxTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	job := map[string]any{
		"mode": "run",
		"file": file,
		"args": args,
		"ctx": map[string]any{
			"app": call.AppID, "user": call.UserID, "session": call.SessionID, "secrets": call.Secrets, "profile": call.Profile,
		},
	}
	res := execute(ctx, appDir, job, host)
	if res.Error == "" && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		res.Error = fmt.Sprintf("stopped after %s", timeout)
	}
	return res
}

var (
	runnerOnce sync.Once
	runnerPath string
	runnerErr  error
)

func runnerFile() (string, error) {
	runnerOnce.Do(func() {
		dir, err := os.MkdirTemp("", "fluxrt-functions-")
		if err != nil {
			runnerErr = err
			return
		}
		p := filepath.Join(dir, "runner.js")
		if err := os.WriteFile(p, runnerJS, 0o444); err != nil {
			runnerErr = err
			return
		}
		_ = os.Chmod(dir, 0o755)
		runnerPath = p
	})
	return runnerPath, runnerErr
}

func bunPath() (string, error) {
	if p, err := exec.LookPath("bun"); err == nil {
		return p, nil
	}
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, ".bun", "bin", "bun")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("functions are unavailable: Bun is not installed on this server")
}

func execute(ctx context.Context, appDir string, job map[string]any, host Host) (res Result) {
	start := time.Now()
	defer func() { res.Duration = time.Since(start).Milliseconds() }()

	bun, err := bunPath()
	if err != nil {
		res.Error = err.Error()
		return res
	}
	runner, err := runnerFile()
	if err != nil {
		res.Error = "functions runner unavailable: " + err.Error()
		return res
	}
	scratch, err := os.MkdirTemp("", "fluxrt-fn-run-")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer os.RemoveAll(scratch)

	env := []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"HOME=" + scratch,
		"TMPDIR=" + scratch,
		"BUN_INSTALL_CACHE_DIR=" + filepath.Join(scratch, ".bun-cache"),
		"NO_COLOR=1",
	}
	ro := []string{filepath.Join(appDir, Dir), filepath.Dir(runner)}
	if !strings.HasPrefix(bun, "/usr/") {
		ro = append(ro, filepath.Dir(bun))
	}
	cmd, release, err := bash.SandboxedCommand(ctx, scratch, ro, true, bun, []string{"--no-install", runner}, env)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer release()
	cmd.WaitDelay = 2 * time.Second

	stdin, err := cmd.StdinPipe()
	if err != nil {
		res.Error = err.Error()
		return res
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		res.Error = err.Error()
		return res
	}
	var stderr strings.Builder
	cmd.Stderr = &limitedWriter{w: &stderr, n: 8 << 10}
	if err := cmd.Start(); err != nil {
		res.Error = "could not start the function: " + err.Error()
		return res
	}
	var writeMu sync.Mutex
	send := func(v any) {
		b, _ := json.Marshal(v)
		writeMu.Lock()
		_, _ = stdin.Write(append(b, '\n'))
		writeMu.Unlock()
	}
	send(job)

	done := false
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), maxOutput+(64<<10))
	for sc.Scan() {
		var msg struct {
			Log     *LogLine `json:"log"`
			Request *struct {
				ID     int            `json:"id"`
				Op     string         `json:"op"`
				SQL    string         `json:"sql"`
				Params []any          `json:"params"`
				User   string         `json:"user"`
				Claims map[string]any `json:"claims"`
				PlanOp string         `json:"plan_op"`
				Plan   string         `json:"plan"`
				Until  *time.Time     `json:"until"`
			} `json:"request"`
			Done   bool            `json:"done"`
			Result json.RawMessage `json:"result"`
			Error  string          `json:"error"`
		}
		if json.Unmarshal(sc.Bytes(), &msg) != nil {
			continue
		}
		switch {
		case msg.Log != nil:
			if len(res.Logs) < maxLogs {
				res.Logs = append(res.Logs, *msg.Log)
			}
		case msg.Request != nil:
			rq := msg.Request
			go func() {
				defer safego.Recover("functions.execute")
				reply := map[string]any{"reply": rq.ID}
				var out any
				var err error
				if rq.Op == "claims" {
					if host == nil {
						err = errors.New("accounts are not available here")
					} else if err = host.SetClaims(ctx, rq.User, rq.Claims); err == nil {
						out = true
					}
				} else if rq.Op == "plan" {
					if host == nil {
						err = errors.New("accounts are not available here")
					} else {
						out, err = host.Plan(ctx, rq.User, rq.PlanOp, rq.Plan, rq.Until)
					}
				} else {
					out, err = answer(ctx, host, rq.Op, rq.SQL, rq.Params)
				}
				if err != nil {
					reply["ok"], reply["error"] = false, err.Error()
				} else {
					reply["ok"], reply["result"] = true, out
				}
				send(reply)
			}()
		case msg.Done:
			done = true
			if msg.Error != "" {
				res.Error = msg.Error
			} else if len(msg.Result) > 0 {
				var v any
				if json.Unmarshal(msg.Result, &v) == nil {
					res.Output = v
				}
			}
		}
		if done {
			break
		}
	}
	if err := sc.Err(); err != nil && !done {
		// A line past the buffer (an answer too large): stop now instead of
		// waiting for the deadline with nobody reading the process.
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		if errors.Is(err, bufio.ErrTooLong) {
			res.Error = "the function's answer is too large (keep it under 1 MB)"
		}
	}
	_ = stdin.Close()
	_ = cmd.Wait()
	if !done && res.Error == "" {
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			res.Error = "the function took too long"
		case strings.TrimSpace(stderr.String()) != "":
			res.Error = lastLines(stderr.String(), 6)
		default:
			res.Error = "the function stopped without an answer"
		}
	}
	return res
}

func answer(ctx context.Context, host Host, op, sql string, params []any) (any, error) {
	switch op {
	case "db":
		if host == nil {
			return nil, errors.New("this app has no database here")
		}
		return host.DB(ctx, sql, params)
	}
	return nil, fmt.Errorf("unknown request %q", op)
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

type limitedWriter struct {
	w io.Writer
	n int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.n <= 0 {
		return len(p), nil
	}
	k := len(p)
	if k > l.n {
		k = l.n
	}
	l.n -= k
	_, _ = l.w.Write(p[:k])
	return len(p), nil
}
