package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fluxrt/fluxrt/runtime/pkg/harness"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy/approval"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/application/toolname"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/functions"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
)

const (
	functionConfirmTimeout = 10 * time.Minute
	functionRunsKept       = 50
	maxFunctionOutput      = 64 << 10
)

// appFunctions keeps each app's function declarations (re-read when its
// functions/ folder changes) and the recent runs the builder reads back.
type appFunctions struct {
	mu    sync.Mutex
	specs map[string]fnSpecs
	runs  map[string][]functionRun
	// refreshing: apps whose functions are being rebuilt and redeployed.
	refreshing map[string]chan struct{}
}

type fnSpecs struct {
	stamp string
	list  []functions.Spec
	// retryAt: the list came from a passing failure (Cloudflare, a timeout),
	// not from the app's code; it is rebuilt after this time.
	retryAt time.Time
}

const functionsRetryAfter = time.Minute

type functionRun struct {
	At       time.Time           `json:"at"`
	Name     string              `json:"name"`
	Args     map[string]any      `json:"args,omitempty"`
	Output   any                 `json:"output,omitempty"`
	Error    string              `json:"error,omitempty"`
	Logs     []functions.LogLine `json:"logs,omitempty"`
	Duration int64               `json:"duration_ms"`
	Test     bool                `json:"test,omitempty"`
}

func newAppFunctions() *appFunctions {
	return &appFunctions{specs: map[string]fnSpecs{}, runs: map[string][]functionRun{}, refreshing: map[string]chan struct{}{}}
}

// stampOf changes whenever a file of the functions folder changes.
func stampOf(dir string) string {
	entries, err := os.ReadDir(filepath.Join(dir, functions.Dir))
	if err != nil {
		return ""
	}
	h := sha256.New()
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		fmt.Fprintf(h, "%s|%d|%d\n", e.Name(), info.Size(), info.ModTime().UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil))
}

// stamp: what the deployed functions depend on (their files; on Cloudflare
// also the secrets, which are bindings of the Worker).
func (f *appFunctions) stamp(ctx context.Context, appID, dir string) string {
	return stampOf(dir)
}

// specsFor returns the app's functions, rebuilding (and redeploying) them when
// they changed. With wait=false a change does not hold the caller: the last
// known functions are returned while the new ones deploy in the background
// (the first time, it waits: there is nothing to return yet).
func (f *appFunctions) specsFor(ctx context.Context, appID, dir string, wait ...bool) []functions.Spec {
	stamp := f.stamp(ctx, appID, dir)
	if stamp == "" {
		return nil
	}
	f.mu.Lock()
	cur, ok := f.specs[appID]
	f.mu.Unlock()
	if ok && cur.stamp == stamp && (cur.retryAt.IsZero() || time.Now().Before(cur.retryAt)) {
		return cur.list
	}
	done := f.refresh(appID, dir, stamp)
	if ok && len(wait) > 0 && !wait[0] {
		return cur.list
	}
	select {
	case <-done:
	case <-ctx.Done():
		return cur.list
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.specs[appID].list
}

// refresh rebuilds an app's functions once at a time; callers share the result.
func (f *appFunctions) refresh(appID, dir, stamp string) chan struct{} {
	f.mu.Lock()
	if ch, ok := f.refreshing[appID]; ok {
		f.mu.Unlock()
		return ch
	}
	ch := make(chan struct{})
	f.refreshing[appID] = ch
	f.mu.Unlock()
	go func() {
		defer safego.Recover("server.refresh")
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		list := functions.Describe(ctx, dir)
		transient := ctx.Err() != nil
		entry := fnSpecs{stamp: stamp, list: list}
		if transient {
			entry.retryAt = time.Now().Add(functionsRetryAfter)
		}
		f.mu.Lock()
		f.specs[appID] = entry
		delete(f.refreshing, appID)
		f.mu.Unlock()
		close(ch)
	}()
	return ch
}

func (f *appFunctions) spec(ctx context.Context, appID, dir, name string) (functions.Spec, bool) {
	for _, s := range f.specsFor(ctx, appID, dir) {
		if s.Name == name && s.Error == "" {
			return s, true
		}
	}
	return functions.Spec{}, false
}

func (f *appFunctions) record(appID string, r functionRun) {
	r.Args = boundedMap(r.Args)
	r.Output = bounded(r.Output)
	if len(r.Logs) > 50 {
		r.Logs = r.Logs[len(r.Logs)-50:]
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	list := append(f.runs[appID], r)
	if len(list) > functionRunsKept {
		list = list[len(list)-functionRunsKept:]
	}
	f.runs[appID] = list
}

// bounded keeps a run's value small in memory (runs are a debugging aid).
func bounded(v any) any {
	raw, err := json.Marshal(v)
	if err != nil || len(raw) <= 8<<10 {
		return v
	}
	return string(raw[:8<<10]) + "… (truncated)"
}

func boundedMap(m map[string]any) map[string]any {
	if v, ok := bounded(m).(string); ok {
		return map[string]any{"_truncated": v}
	}
	return m
}

// drop forgets everything about a removed app.
func (f *appFunctions) drop(appID string) {
	f.mu.Lock()
	delete(f.specs, appID)
	delete(f.runs, appID)
	f.mu.Unlock()
}

func (f *appFunctions) recent(appID, name string) []functionRun {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []functionRun
	for i := len(f.runs[appID]) - 1; i >= 0; i-- {
		r := f.runs[appID][i]
		if name == "" || r.Name == name {
			out = append(out, r)
		}
	}
	return out
}

// changed: the app was reloaded; rebuild its functions now, in the background,
// so its next conversation turn does not wait for the deploy.
func (f *appFunctions) changed(appID, dir string) {
	if dir == "" {
		return
	}
	if st := f.stamp(context.Background(), appID, dir); st != "" {
		f.mu.Lock()
		cur, ok := f.specs[appID]
		f.mu.Unlock()
		if !ok || cur.stamp != st {
			f.refresh(appID, dir, st)
		}
	}
}

// toolSpecs: the app's working functions, as tools of its agent.
func (d *Daemon) appFunctionTools(appID, dir string) []llm.ToolSpec {
	if d.functions == nil {
		return nil
	}
	var out []llm.ToolSpec
	for _, s := range d.functions.specsFor(context.Background(), appID, dir, false) {
		if s.Error != "" || s.NotAgent {
			continue
		}
		desc := strings.TrimSpace(s.Description)
		if s.Confirm {
			desc += " The user approves each call before it runs."
		}
		out = append(out, llm.ToolSpec{
			Name:        strings.ReplaceAll(toolname.FunctionToolPrefix+s.Name, ".", "__"),
			Description: desc,
			Parameters:  s.Parameters,
		})
	}
	return out
}

// functionsHost answers a function's requests: the app's own database.
type functionsHost struct {
	d     *Daemon
	appID string
	dir   string
}

func (h functionsHost) SetClaims(ctx context.Context, userID string, claims map[string]any) error {
	return h.d.setAppUserClaims(ctx, h.appID, userID, claims)
}

func (h functionsHost) Plan(ctx context.Context, userID, op, plan string, until *time.Time) (any, error) {
	return h.d.appUserPlan(ctx, h.appID, userID, op, plan, until)
}

func (h functionsHost) DB(ctx context.Context, stmt string, params []any) (any, error) {
	db, err := openAppDB(h.dir)
	if err != nil {
		return nil, err
	}
	res, err := runOnAppDB(ctx, db, stmt, params)
	if err != nil {
		return nil, err
	}
	if res.Rows != nil {
		return res.Rows, nil
	}
	return map[string]any{"rows_written": res.RowsWritten}, nil
}

// functionBridge runs the agent's calls to its app's functions.
type functionBridge struct{ d *Daemon }

func (b functionBridge) RunFunction(ctx context.Context, req harness.FunctionRequest) (harness.FunctionResult, error) {
	d := b.d
	if d.functions == nil || d.appMgr == nil {
		return harness.FunctionResult{}, errors.New("app functions are not wired")
	}
	app, err := d.appMgr.Get(ctx, req.AppID)
	if err != nil || app == nil || app.BundleDir == "" || app.Meta == nil {
		return harness.FunctionResult{}, errors.New("this app has no functions")
	}
	spec, ok := d.functions.spec(ctx, req.AppID, app.BundleDir, req.Name)
	if !ok || spec.NotAgent {
		return harness.FunctionResult{}, fmt.Errorf("no working function %q in this app", req.Name)
	}
	if spec.Confirm {
		approved, reason, err := d.confirmFunction(ctx, req, spec)
		if err != nil {
			return harness.FunctionResult{}, err
		}
		if !approved {
			if reason == "" {
				reason = "the user declined"
			}
			return harness.FunctionResult{Failed: true, Reason: reason}, nil
		}
	}
	owner := app.Meta.OwnerUserID
	call := functions.Call{AppID: req.AppID, UserID: req.UserID, SessionID: req.SessionID, Profile: d.endUserProfile(ctx, req.UserID)}
	if owner != "" {
		call.Secrets = d.ensureSecretStore().values(owner, req.AppID)
	}
	res := d.functions.run(ctx, d, req.AppID, app.BundleDir, req.Name, req.Args, call, spec.Timeout)
	d.functions.record(req.AppID, functionRun{At: time.Now(), Name: req.Name, Args: req.Args, Output: res.Output, Error: res.Error, Logs: res.Logs, Duration: res.Duration})
	if res.Error != "" {
		return harness.FunctionResult{Failed: true, Reason: res.Error}, nil
	}
	if b, err := json.Marshal(res.Output); err == nil && len(b) > maxFunctionOutput {
		return harness.FunctionResult{Output: string(b[:maxFunctionOutput]) + "\n[truncated]"}, nil
	}
	return harness.FunctionResult{Output: res.Output}, nil
}

// confirmFunction asks the person in the conversation to approve the call.
func (d *Daemon) confirmFunction(ctx context.Context, req harness.FunctionRequest, spec functions.Spec) (bool, string, error) {
	if d.approvalRegistry == nil || d.sessionStore == nil {
		return false, "", errors.New("approvals are not available here")
	}
	sid := req.SessionID
	if root, _, isSub := sessionstore.SubAgentSession(sid); isSub {
		sid = root
	}
	id := uuid.NewString()
	ask := spec.ConfirmText
	if ask == "" {
		ask = spec.Description
	}
	pending := d.approvalRegistry.Arm(id)
	if _, err := d.sessionStore.AppendDurable(ctx, sessionstore.Event{
		Type: sessionstore.EventApprovalRequest, SessionID: sid, AppID: req.AppID, UserID: req.UserID,
		Approval: &sessionstore.ApprovalPayload{
			ID: id, Kind: "tool_call", Status: "pending",
			Reason:     ask,
			ToolName:   req.Name,
			ToolParams: req.Args,
			Payload:    map[string]any{"summary": ask},
		},
	}); err != nil {
		return false, "", err
	}
	res := pending.Wait(ctx, functionConfirmTimeout)
	switch res.Result {
	case approval.ResultApproved, approval.ResultApprovedAlways:
		return true, "", nil
	case approval.ResultTimeout:
		_, _ = d.sessionStore.AppendDurable(context.WithoutCancel(ctx), sessionstore.Event{
			Type: sessionstore.EventApprovalDenied, SessionID: sid, AppID: req.AppID, UserID: req.UserID,
			Approval: &sessionstore.ApprovalPayload{ID: id, Status: "expired", Reason: "timeout"},
		})
		return false, "the user did not answer", nil
	case approval.ResultDenied:
		return false, res.Reason, nil
	default:
		return false, "", errors.New("cancelled")
	}
}

var _ harness.FunctionBridge = functionBridge{}

// GET /api/apps/{app_id}/functions — the app's functions and their state (owner).
func (d *Daemon) listAppFunctions(w http.ResponseWriter, r *http.Request) {
	app, ok := d.ownedAppBundle(w, r)
	if !ok {
		return
	}
	specs := d.functions.specsFor(r.Context(), app.Meta.AppID, app.BundleDir)
	if specs == nil {
		specs = []functions.Spec{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"functions": specs})
}

// POST /api/apps/{app_id}/functions/{name}/test {args} — run one now, as the
// owner, outside any conversation (no confirmation), and report everything.
func (d *Daemon) testAppFunction(w http.ResponseWriter, r *http.Request) {
	app, ok := d.ownedAppBundle(w, r)
	if !ok {
		return
	}
	name := chi.URLParam(r, "name")
	var body struct {
		Args map[string]any `json:"args"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body)
	appID := app.Meta.AppID
	var spec functions.Spec
	for _, s := range d.functions.specsFor(r.Context(), appID, app.BundleDir) {
		if s.Name == name {
			spec = s
		}
	}
	if spec.Name == "" {
		writeError(w, http.StatusNotFound, "not_found", "no function "+name+" in this app")
		return
	}
	if spec.Error != "" {
		writeJSON(w, http.StatusOK, functions.Result{Error: "the file does not load: " + spec.Error})
		return
	}
	user := userIDOf(r.Context())
	call := functions.Call{AppID: appID, UserID: user, Secrets: d.ensureSecretStore().values(app.Meta.OwnerUserID, appID)}
	res := d.functions.run(r.Context(), d, appID, app.BundleDir, name, body.Args, call, spec.Timeout)
	d.functions.record(appID, functionRun{At: time.Now(), Name: name, Args: body.Args, Output: res.Output, Error: res.Error, Logs: res.Logs, Duration: res.Duration, Test: true})
	writeJSON(w, http.StatusOK, res)
}

// GET /api/apps/{app_id}/functions/runs?name= — the latest runs (owner).
func (d *Daemon) appFunctionRuns(w http.ResponseWriter, r *http.Request) {
	app, ok := d.ownedAppBundle(w, r)
	if !ok {
		return
	}
	runs := d.functions.recent(app.Meta.AppID, r.URL.Query().Get("name"))
	if runs == nil {
		runs = []functionRun{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (d *Daemon) ownedAppBundle(w http.ResponseWriter, r *http.Request) (*appmgr.RuntimeApp, bool) {
	if d.functions == nil || !d.requireAppOwner(w, r) {
		if d.functions == nil {
			writeError(w, http.StatusServiceUnavailable, "unavailable", "app functions are not available here")
		}
		return nil, false
	}
	app, err := d.appMgr.Get(r.Context(), chi.URLParam(r, "app_id"))
	if err != nil || app == nil || app.Meta == nil || app.BundleDir == "" {
		writeError(w, http.StatusNotFound, "not_found", "app not found")
		return nil, false
	}
	return app, true
}

// run calls a function where it lives: Cloudflare, or the local sandbox.
func (f *appFunctions) run(ctx context.Context, d *Daemon, appID, dir, name string, args map[string]any, call functions.Call, timeout time.Duration) functions.Result {
	return functions.Run(ctx, dir, name, args, call, functionsHost{d: d, appID: appID, dir: dir}, timeout)
}

// Short: the person's labels (claims) ride in it, so a revoked role ends
// within minutes; the SDK renews it on its own.
const screenTokenTTL = 10 * time.Minute

// screenCaller: who may run an app's screen functions — its end users (the
// embed guard already limited them to the apps their project exposes) or a
// FluxRT user who can see the app; nobody else.
func (d *Daemon) screenCaller(w http.ResponseWriter, r *http.Request) (string, bool) {
	user := userIDOf(r.Context())
	if user == "" || user == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return "", false
	}
	if embedUserOf(r.Context()) == nil && !d.appVisibleGate(w, r, chi.URLParam(r, "app_id")) {
		return "", false
	}
	return user, true
}

// GET /api/apps/{app_id}/functions/access — how this app's screens call its
// screen functions, for the person signed in: straight to Cloudflare with a
// short-lived token (the daemon is not on the way), or through the daemon.
func (d *Daemon) appFunctionsAccess(w http.ResponseWriter, r *http.Request) {
	if d.functions == nil || d.appMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "app functions are not available here")
		return
	}
	user, ok := d.screenCaller(w, r)
	if !ok {
		return
	}
	app, err := d.appMgr.Get(r.Context(), chi.URLParam(r, "app_id"))
	if err != nil || app == nil || app.Meta == nil || app.BundleDir == "" {
		writeError(w, http.StatusNotFound, "not_found", "app not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mode": "daemon"})
	_ = user
}

// POST /api/apps/{app_id}/functions/{name}/call {args} — a screen function,
// through the daemon (local development, or when the direct path is unavailable).
func (d *Daemon) callScreenFunction(w http.ResponseWriter, r *http.Request) {
	if d.functions == nil || d.appMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "app functions are not available here")
		return
	}
	user, ok := d.screenCaller(w, r)
	if !ok {
		return
	}
	app, err := d.appMgr.Get(r.Context(), chi.URLParam(r, "app_id"))
	if err != nil || app == nil || app.Meta == nil || app.BundleDir == "" {
		writeError(w, http.StatusNotFound, "not_found", "app not found")
		return
	}
	name := chi.URLParam(r, "name")
	spec, ok := d.functions.spec(r.Context(), app.Meta.AppID, app.BundleDir, name)
	if !ok || !spec.Screen {
		writeError(w, http.StatusNotFound, "not_found", "no screen function "+name)
		return
	}
	var args map[string]any
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&args)
	call := functions.Call{AppID: app.Meta.AppID, UserID: user, Profile: d.endUserProfile(r.Context(), user)}
	if app.Meta.OwnerUserID != "" {
		call.Secrets = d.ensureSecretStore().values(app.Meta.OwnerUserID, app.Meta.AppID)
	}
	res := d.functions.run(r.Context(), d, app.Meta.AppID, app.BundleDir, name, args, call, spec.Timeout)
	if res.Error != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": res.Error})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"output": res.Output})
}
