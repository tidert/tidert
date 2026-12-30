package channelhost

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/pkg/channel"
)

func TestInstancesFollowWhatTheAppsAskFor(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	installEcho(t, root, "1.0.0")
	store := newStore(t)
	people := NewDirectory(store)
	var wanted []Wanted
	m := NewManager(people, func() ([]Wanted, error) { return wanted, nil }, time.Hour)
	host := NewHost(store, channel.Catalog{Dirs: []string{root}}, people, &fakeRuntime{}, Settings{})
	m.Serve(host, NewAPI("", m.Key))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	post := func(instance, secret string) int {
		r := httptest.NewRequest(http.MethodPost, "/channels/"+instance, strings.NewReader("{}"))
		r.Header.Set("X-Echo-Secret", secret)
		rec := httptest.NewRecorder()
		m.ServeWebhook(rec, r, instance, "")
		return rec.Code
	}
	ask := func(secret, key string, err error) Wanted {
		return Wanted{
			Spec:   InstanceSpec{ID: "support", App: "helper", Channel: "echo@1"},
			Values: map[string]any{"api_base": "http://127.0.0.1:1", "webhook_secret": secret}, Key: key, Err: err,
		}
	}
	// 400 is the plugin refusing an empty message after it accepted the secret.
	expect := func(when, secret string, code int, key string) {
		t.Helper()
		m.reconcile(ctx)
		if got := post("support", secret); got != code || m.Key("support") != key {
			t.Fatalf("%s: answered %d with key %q, want %d with %q", when, got, m.Key("support"), code, key)
		}
	}

	wanted = []Wanted{ask("s", "k1", errors.New("the daemon does not answer"))}
	expect("before its secrets can be read", "s", 404, "")
	wanted = []Wanted{ask("s", "k1", nil), {Spec: InstanceSpec{ID: "broken", Channel: "missing@1"}}}
	expect("asked for, beside one that cannot open", "s", 400, "k1")
	if code := post("broken", "s"); code != http.StatusServiceUnavailable {
		t.Fatalf("an instance that cannot open for now answers %d, so the platform drops its messages", code)
	}
	_, before, _ := host.instance("support")
	wanted = []Wanted{ask("s", "k1b", nil)}
	expect("with only a new project key", "s", 400, "k1b")
	if _, after, _ := host.instance("support"); after != before {
		t.Fatal("a new project key reopened the instance")
	}
	wanted = []Wanted{ask("", "", errors.New("the daemon does not answer"))}
	expect("while its secrets cannot be read", "s", 400, "k1b")
	wanted = []Wanted{ask("new", "k2", nil)}
	expect("with a new secret", "new", 400, "k2")
	expect("the old secret", "s", 401, "k2")
	wanted = nil
	expect("no longer asked for", "new", 404, "")
}

type recordedLog struct {
	level slog.Level
	msg   string
	attrs map[string]string
}

type recordingHandler struct {
	mu      sync.Mutex
	records []recordedLog
}

func (h *recordingHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *recordingHandler) Handle(_ context.Context, r slog.Record) error {
	attrs := map[string]string{}
	r.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.String()
		return true
	})
	h.mu.Lock()
	h.records = append(h.records, recordedLog{level: r.Level, msg: r.Message, attrs: attrs})
	h.mu.Unlock()
	return nil
}

func (h *recordingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recordingHandler) WithGroup(string) slog.Handler      { return h }

func (h *recordingHandler) take() []recordedLog {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := append([]recordedLog(nil), h.records...)
	h.records = nil
	return out
}

func countLogs(logs []recordedLog, level slog.Level, msg string) int {
	n := 0
	for _, l := range logs {
		if l.level == level && l.msg == msg {
			n++
		}
	}
	return n
}

func TestReconcileLogsProblemsOncePerStateChange(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	installEcho(t, root, "1.0.0")
	store := newStore(t)
	people := NewDirectory(store)

	var (
		wanted    []Wanted
		wantedErr error
	)
	rec := &recordingHandler{}
	m := NewManager(people, func() ([]Wanted, error) { return wanted, wantedErr }, time.Hour)
	host := NewHost(store, channel.Catalog{Dirs: []string{root}}, people, &fakeRuntime{}, Settings{
		Plugin: Options{Log: slog.New(rec)},
	})
	m.Serve(host, NewAPI("", m.Key))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	post := func(instance string) int {
		r := httptest.NewRequest(http.MethodPost, "/channels/"+instance, strings.NewReader("{}"))
		rec := httptest.NewRecorder()
		m.ServeWebhook(rec, r, instance, "")
		return rec.Code
	}
	askEcho := func(id, secret string, err error) Wanted {
		return Wanted{
			Spec:   InstanceSpec{ID: id, App: "helper", Channel: "echo@1"},
			Values: map[string]any{"api_base": "http://127.0.0.1:1", "webhook_secret": secret},
			Key:    "k1",
			Err:    err,
		}
	}

	// 1. Failing wanted() logs once while the error is unchanged, logs again when the error changes,
	// and logs again if it fails after recovering.
	wantedErr = errors.New("database unavailable")
	for range 3 {
		m.reconcile(ctx)
	}
	if got := countLogs(rec.take(), slog.LevelWarn, "channel: the apps could not be read"); got != 1 {
		t.Fatalf("repeated wanted() failure logged %d warnings, want 1", got)
	}
	wantedErr = errors.New("corrupt manifest")
	for range 2 {
		m.reconcile(ctx)
	}
	if got := countLogs(rec.take(), slog.LevelWarn, "channel: the apps could not be read"); got != 1 {
		t.Fatalf("changed wanted() failure logged %d warnings, want 1", got)
	}
	wantedErr = nil
	m.reconcile(ctx)
	_ = rec.take()
	wantedErr = errors.New("database unavailable")
	m.reconcile(ctx)
	if got := countLogs(rec.take(), slog.LevelWarn, "channel: the apps could not be read"); got != 1 {
		t.Fatalf("wanted() failure after recovery logged %d warnings, want 1", got)
	}
	wantedErr = nil

	// 2. Unconfigured instance settings and failing Open each log once, remain visible (Error level + 503),
	// and log again when the failure reason changes.
	wanted = []Wanted{
		askEcho("support", "s", errors.New("the secret of the resolver is not set")),
		{Spec: InstanceSpec{ID: "broken", App: "helper", Channel: "missing@1"}},
	}
	for range 3 {
		m.reconcile(ctx)
	}
	batch := rec.take()
	if got := countLogs(batch, slog.LevelWarn, "channel: the settings of an instance could not be read"); got != 1 {
		t.Fatalf("repeated settings error logged %d warnings, want 1", got)
	}
	if got := countLogs(batch, slog.LevelError, "channel: instance not opened"); got != 1 {
		t.Fatalf("repeated open error logged %d errors, want 1", got)
	}
	if code := post("broken"); code != http.StatusServiceUnavailable {
		t.Fatalf("unopened instance answered %d, want 503", code)
	}

	wanted = []Wanted{
		askEcho("support", "s", errors.New("the project key of the channel is not set")),
		{Spec: InstanceSpec{ID: "broken", App: "helper", Channel: "other-missing@1"}},
	}
	for range 2 {
		m.reconcile(ctx)
	}
	batch = rec.take()
	if got := countLogs(batch, slog.LevelWarn, "channel: the settings of an instance could not be read"); got != 1 {
		t.Fatalf("changed settings error logged %d warnings, want 1", got)
	}
	if got := countLogs(batch, slog.LevelError, "channel: instance not opened"); got != 1 {
		t.Fatalf("changed open error logged %d errors, want 1", got)
	}

	// 3. When both instances become valid they open; if an open instance temporarily loses its settings,
	// recovers, and later loses them again, the second outage is logged again.
	wanted = []Wanted{askEcho("support", "s", nil), askEcho("broken", "s", nil)}
	m.reconcile(ctx)
	if got := countLogs(rec.take(), slog.LevelInfo, "channel: instance open"); got != 2 {
		t.Fatalf("newly opened instances logged %d open lines, want 2", got)
	}

	wanted = []Wanted{askEcho("support", "s", errors.New("the daemon does not answer")), askEcho("broken", "s", nil)}
	for range 3 {
		m.reconcile(ctx)
	}
	if got := countLogs(rec.take(), slog.LevelWarn, "channel: the settings of an instance could not be read"); got != 1 {
		t.Fatalf("settings outage on open instance logged %d warnings, want 1", got)
	}
	wanted = []Wanted{askEcho("support", "s", nil), askEcho("broken", "s", nil)}
	m.reconcile(ctx)
	_ = rec.take()
	wanted = []Wanted{askEcho("support", "s", errors.New("the daemon does not answer")), askEcho("broken", "s", nil)}
	m.reconcile(ctx)
	if got := countLogs(rec.take(), slog.LevelWarn, "channel: the settings of an instance could not be read"); got != 1 {
		t.Fatalf("second settings outage after recovery logged %d warnings, want 1", got)
	}

	// 4. An open instance that is reconfigured to a broken channel logs its open failure again;
	// removing a failing instance and re-adding it logs freshly.
	wanted = []Wanted{askEcho("support", "s", nil), {Spec: InstanceSpec{ID: "broken", App: "helper", Channel: "missing@1"}}}
	for range 2 {
		m.reconcile(ctx)
	}
	if got := countLogs(rec.take(), slog.LevelError, "channel: instance not opened"); got != 1 {
		t.Fatalf("reconfigured broken instance logged %d errors, want 1", got)
	}
	wanted = []Wanted{askEcho("support", "s", nil)}
	m.reconcile(ctx)
	_ = rec.take()
	wanted = []Wanted{askEcho("support", "s", nil), {Spec: InstanceSpec{ID: "broken", App: "helper", Channel: "missing@1"}}}
	m.reconcile(ctx)
	if got := countLogs(rec.take(), slog.LevelError, "channel: instance not opened"); got != 1 {
		t.Fatalf("re-added broken instance logged %d errors, want 1", got)
	}
}
