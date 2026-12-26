package background

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/tidert/tidert/runtime/internal/application/background/adapter"
	"github.com/tidert/tidert/runtime/internal/application/background/adapter/cron"
	"github.com/tidert/tidert/runtime/internal/application/background/adapter/telegram"
	"github.com/tidert/tidert/runtime/internal/application/background/adapter/webhook"
	"github.com/tidert/tidert/runtime/internal/application/background/channels"
	"github.com/tidert/tidert/runtime/internal/application/background/processor"
	"github.com/tidert/tidert/runtime/internal/application/background/service"
	"github.com/tidert/tidert/runtime/internal/application/background/store"
	"github.com/tidert/tidert/runtime/internal/application/background/userauth"
)

func newRearmTestStore(t *testing.T) *store.Store {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "bg.db") + "?_pragma=busy_timeout(5000)"
	gdb, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	sqlDB, _ := gdb.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	st := store.New(gdb)
	if err := st.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return st
}

// waitCronLive blocks until ca.Start has actually taken hold (a.ctx set),
// proven by a throwaway Arm/Disarm round-trip returning true. A single
// generous sleep, not a tight poll loop: repeatedly hammering Arm's mutex
// from this goroutine was observed to starve the freshly spawned Start
// goroutine of a chance to run at all.
func waitCronLive(t *testing.T, ca *cron.Adapter) {
	t.Helper()
	sched, err := cron.Parse("0 0 1 1 *")
	if err != nil {
		t.Fatalf("parse sentinel schedule: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	if !ca.Arm(cron.Provider{Name: "__sentinel__", Schedule: sched}) {
		t.Fatal("cron adapter never went live")
	}
	ca.Disarm("__sentinel__")
}

// TestOnly arms exactly like production - real cron tick, real webhook
// route - it's only a DB label for the UI's debug badge. An "Install for
// Test" app that doesn't run for real proves nothing about whether it'll
// work once published.
func TestRearm_TestOnly_ArmsLiveCronAndWebhookJustLikeProduction(t *testing.T) {
	st := newRearmTestStore(t)
	mgr := processor.NewManager(st, adapter.NewRegistry())
	ca := cron.New(nil)
	wa := webhook.New(nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = ca.Start(ctx, mgr.Sink()) }()
	waitCronLive(t, ca)

	rearm := rearmFunc(nil, st, mgr, ca, nil, wa, nil, nil, nil, nil, nil)

	// --- cron: test-only must tick for real, same as production ---
	if _, err := rearm(context.Background(), service.CreateTriggerRequest{
		AppID: "demo", Provider: "morning-scan", Adapter: "cron",
		Schedule: "0 9 * * *", Message: "go", TestOnly: true, BoundUserID: "u1",
	}); err != nil {
		t.Fatalf("test-only cron rearm: %v", err)
	}
	if !ca.Disarm(processor.ChannelProviderName("morning-scan", "u1")) {
		t.Fatal("a test-only cron trigger must be armed against the live ticker, same as production")
	}

	// --- webhook: test-only must be publicly reachable, same as production ---
	if _, err := rearm(context.Background(), service.CreateTriggerRequest{
		AppID: "demo", Provider: "inbox", Adapter: "webhook",
		Config:     map[string]any{"inbound_path": "/hook/inbox-test"},
		Activation: &channels.ActivationConfig{Message: "go", Session: channels.SessionPerEvent},
		TestOnly:   true,
	}); err != nil {
		t.Fatalf("test-only webhook rearm: %v", err)
	}
	rr := httptest.NewRecorder()
	wa.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/hook/inbox-test", nil))
	if rr.Code == http.StatusNotFound {
		t.Fatalf("a test-only webhook must be live-reachable just like production, got status %d", rr.Code)
	}

	// --- publish (TestOnly:false) on the SAME provider keeps it live, only the label changes ---
	if _, err := rearm(context.Background(), service.CreateTriggerRequest{
		AppID: "demo", Provider: "morning-scan", Adapter: "cron",
		Schedule: "0 9 * * *", Message: "go", BoundUserID: "u1",
	}); err != nil {
		t.Fatalf("publish cron rearm: %v", err)
	}
	if !ca.Disarm(processor.ChannelProviderName("morning-scan", "u1")) {
		t.Fatal("publishing must keep the SAME trigger armed against the live ticker")
	}

	if _, err := rearm(context.Background(), service.CreateTriggerRequest{
		AppID: "demo", Provider: "inbox", Adapter: "webhook",
		Config:     map[string]any{"inbound_path": "/hook/inbox-test"},
		Activation: &channels.ActivationConfig{Message: "go", Session: channels.SessionPerEvent},
	}); err != nil {
		t.Fatalf("publish webhook rearm: %v", err)
	}
	rr2 := httptest.NewRecorder()
	wa.Handler().ServeHTTP(rr2, httptest.NewRequest(http.MethodPost, "/hook/inbox-test", nil))
	if rr2.Code == http.StatusNotFound {
		t.Fatal("publishing must keep the webhook live-reachable")
	}

	// --- publishing flips only the TestOnly label, Enabled was already true ---
	tr, err := st.GetTrigger(context.Background(), processor.TriggerIDForUser("demo", "morning-scan", "u1"))
	if err != nil {
		t.Fatalf("GetTrigger: %v", err)
	}
	if !tr.Enabled || tr.TestOnly {
		t.Fatalf("after publish the row must read Enabled:true, TestOnly:false, got %+v", tr)
	}
}

func TestRearm_APIKeySavedForOwner(t *testing.T) {
	st := newRearmTestStore(t)
	mgr := processor.NewManager(st, adapter.NewRegistry())
	ca := cron.New(nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = ca.Start(ctx, mgr.Sink()) }()
	waitCronLive(t, ca)

	uaDSN := filepath.Join(t.TempDir(), "ua.db")
	uadb, err := gorm.Open(sqlite.Open(uaDSN), &gorm.Config{})
	if err != nil {
		t.Fatalf("open userauth db: %v", err)
	}
	uaStore := userauth.NewStore(uadb)
	if err := uaStore.Migrate(); err != nil {
		t.Fatalf("migrate userauth: %v", err)
	}
	umgr := userauth.NewManager(uaStore, nil)

	rearm := rearmFunc(nil, st, mgr, ca, nil, nil, nil, nil, nil, nil, umgr)
	if _, err := rearm(context.Background(), service.CreateTriggerRequest{
		AppID: "demo", Provider: "morning-scan", Adapter: "cron",
		Schedule: "0 9 * * *", Message: "go",
		Owner: "alice", APIKey: "test-key-abc",
	}); err != nil {
		t.Fatalf("rearm: %v", err)
	}

	row, ok := uaStore.Get(context.Background(), "alice")
	if !ok {
		t.Fatal("owner's api key was never stored")
	}
	if row.APIKey != "test-key-abc" {
		t.Fatalf("api key = %q, want test-key-abc", row.APIKey)
	}
}

type memCursors struct {
	mu sync.Mutex
	m  map[string]string
}

func (c *memCursors) Cursor(_ context.Context, k string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[k]
}
func (c *memCursors) SetCursor(_ context.Context, k, v string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[k] = v
	return nil
}

type fakeTelegramServer struct {
	mu      sync.Mutex
	updates []map[string]any
}

func (f *fakeTelegramServer) server(t *testing.T) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
			var res []map[string]any
			for _, u := range f.updates {
				if int(u["update_id"].(int)) >= offset {
					res = append(res, u)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": res})
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			_, _ = io.ReadAll(r.Body)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func TestRearm_Telegram_ActuallyArmsLivePoller(t *testing.T) {
	st := newRearmTestStore(t)
	reg := adapter.NewRegistry()
	mgr := processor.NewManager(st, reg)
	ta := telegram.New(nil, &memCursors{m: map[string]string{}}, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = ta.Start(ctx, mgr.Sink()) }()

	f := &fakeTelegramServer{}
	srv := f.server(t)

	rearm := rearmFunc(nil, st, mgr, nil, nil, nil, nil, ta, nil, nil, nil)
	if _, err := rearm(context.Background(), service.CreateTriggerRequest{
		AppID: "demo", Provider: "bot", Adapter: "telegram", BoundUserID: "u1",
		Config:     map[string]any{"token": "T", "api_base": srv.URL, "interval": 0.01},
		Activation: &channels.ActivationConfig{Message: "go", Session: channels.SessionPerEvent},
	}); err != nil {
		t.Fatalf("rearm: %v", err)
	}

	time.Sleep(50 * time.Millisecond)
	f.mu.Lock()
	f.updates = []map[string]any{{
		"update_id": 1,
		"message": map[string]any{
			"message_id": 1, "text": "hi",
			"date": time.Now().Unix(),
			"chat": map[string]any{"id": int64(100)},
		},
	}}
	f.mu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	var jobs []store.Job
	for time.Now().Before(deadline) {
		var err error
		jobs, err = st.Claim(context.Background(), 1, 30_000_000_000)
		if err != nil {
			t.Fatalf("claim: %v", err)
		}
		if len(jobs) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(jobs) != 1 {
		t.Fatal("a telegram trigger armed via rearmFunc must actually poll and enqueue a job - Arm() was never wired into the live adapter")
	}
	if jobs[0].AppID != "demo" {
		t.Fatalf("job routed to wrong app: %+v", jobs[0])
	}
}

// A user pausing a cron trigger from Studio must stay paused across a
// redeploy/autosave that re-pushes the same app YAML - the bug being fixed
// here is that rearmFunc treated "provider present in the YAML" as "must be
// live", unconditionally restarting the cron ticker and flipping the DB row
// back to enabled even though the user explicitly paused it.
func TestRearm_PausedCronTriggerStaysDisarmedAcrossReArm(t *testing.T) {
	st := newRearmTestStore(t)
	mgr := processor.NewManager(st, adapter.NewRegistry())
	ca := cron.New(nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = ca.Start(ctx, mgr.Sink()) }()
	waitCronLive(t, ca)

	rearm := rearmFunc(nil, st, mgr, ca, nil, nil, nil, nil, nil, nil, nil)

	req := service.CreateTriggerRequest{
		AppID: "demo", Provider: "daily", Adapter: "cron",
		Schedule: "0 9 * * *", Message: "go", BoundUserID: "u1",
	}
	if _, err := rearm(context.Background(), req); err != nil {
		t.Fatalf("initial rearm: %v", err)
	}
	id := processor.TriggerIDForUser("demo", "daily", "u1")
	tr, err := st.GetTrigger(context.Background(), id)
	if err != nil || !tr.Enabled {
		t.Fatalf("fresh trigger must be enabled: enabled=%v err=%v", tr.Enabled, err)
	}

	// Pause: exactly what the /disable endpoint does (disarmFunc + DB flag).
	if !ca.Disarm(processor.ChannelProviderName("daily", "u1")) {
		t.Fatal("expected the cron ticker to be live before pausing")
	}
	if _, err := st.SetTriggerEnabled(context.Background(), id, false); err != nil {
		t.Fatalf("pause: %v", err)
	}

	// Redeploy/autosave re-pushes the identical trigger config.
	if _, err := rearm(context.Background(), req); err != nil {
		t.Fatalf("re-arm after pause: %v", err)
	}

	if ca.Disarm(processor.ChannelProviderName("daily", "u1")) {
		t.Fatal("re-arming a paused trigger's config must not restart the live cron ticker")
	}
	tr, err = st.GetTrigger(context.Background(), id)
	if err != nil {
		t.Fatalf("get after re-arm: %v", err)
	}
	if tr.Enabled {
		t.Fatal("re-arming a paused trigger's config must not flip it back to enabled in the DB")
	}
}

func TestLoadDisabledProviders_ExcludesEnabledIncludesDisabled(t *testing.T) {
	st := newRearmTestStore(t)
	ctx := context.Background()
	mgr := processor.NewManager(st, adapter.NewRegistry())

	id, err := mgr.Arm(ctx, processor.TriggerSpec{AppID: "demo", Provider: "daily", Adapter: "cron"})
	if err != nil {
		t.Fatalf("arm: %v", err)
	}
	if _, err := st.SetTriggerEnabled(ctx, id, false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if _, err := mgr.Arm(ctx, processor.TriggerSpec{AppID: "demo", Provider: "live", Adapter: "cron"}); err != nil {
		t.Fatalf("arm live: %v", err)
	}

	disabled, err := loadDisabledProviders(ctx, st)
	if err != nil {
		t.Fatalf("loadDisabledProviders: %v", err)
	}
	if !disabled["demo\x00daily"] {
		t.Fatal("paused trigger must be reported as disabled")
	}
	if disabled["demo\x00live"] {
		t.Fatal("enabled trigger must not be reported as disabled")
	}
}

func TestLoadDisabledWebhookNames_OnlyWebhookAdapter(t *testing.T) {
	st := newRearmTestStore(t)
	ctx := context.Background()
	mgr := processor.NewManager(st, adapter.NewRegistry())

	hookID, err := mgr.Arm(ctx, processor.TriggerSpec{AppID: "demo", Provider: "inbox", Adapter: "webhook"})
	if err != nil {
		t.Fatalf("arm webhook: %v", err)
	}
	if _, err := st.SetTriggerEnabled(ctx, hookID, false); err != nil {
		t.Fatalf("disable webhook: %v", err)
	}
	cronID, err := mgr.Arm(ctx, processor.TriggerSpec{AppID: "demo", Provider: "daily", Adapter: "cron"})
	if err != nil {
		t.Fatalf("arm cron: %v", err)
	}
	if _, err := st.SetTriggerEnabled(ctx, cronID, false); err != nil {
		t.Fatalf("disable cron: %v", err)
	}

	disabled, err := loadDisabledWebhookNames(ctx, st)
	if err != nil {
		t.Fatalf("loadDisabledWebhookNames: %v", err)
	}
	if !disabled["inbox"] {
		t.Fatal("paused webhook must be reported")
	}
	if len(disabled) != 1 {
		t.Fatalf("a same-named paused cron trigger must not leak in via provider name alone: %v", disabled)
	}
}

func TestFilterDisabled_DropsMatchingKeysOnly(t *testing.T) {
	type item struct{ name string }
	in := []item{{"a"}, {"b"}, {"c"}}
	out := filterDisabled(in, map[string]bool{"b": true}, func(i item) string { return i.name })
	if len(out) != 2 || out[0].name != "a" || out[1].name != "c" {
		t.Fatalf("unexpected filter result: %+v", out)
	}
	if same := filterDisabled(in, nil, func(i item) string { return i.name }); len(same) != len(in) {
		t.Fatalf("no disabled set must return input unchanged: %+v", same)
	}
}

func TestHealUnboundSchedules_AnOlderReminderIsBoundToItsOwnerSoItTicks(t *testing.T) {
	st := newRearmTestStore(t)
	ctx := context.Background()
	rows := []store.Trigger{
		{ID: "old-sched", AppID: "chat", Provider: "sched-a", Adapter: "cron", Kind: "schedule", Enabled: true,
			ConfigJSON: `{"schedule":"*/2 * * * *","activation":{"Owner":"user-1","Session":"s1"}}`},
		{ID: "manifest-cron", AppID: "watch", Provider: "tick", Adapter: "cron", Kind: "channel", Enabled: true,
			ConfigJSON: `{"schedule":"*/15 * * * *","activation":{"Owner":"user-1"}}`},
		{ID: "no-owner", AppID: "chat", Provider: "sched-b", Adapter: "cron", Kind: "schedule", Enabled: true,
			ConfigJSON: `{"schedule":"*/2 * * * *","activation":{}}`},
	}
	for i := range rows {
		if err := st.DB().Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	n, err := healUnboundSchedules(ctx, st)
	if err != nil || n != 1 {
		t.Fatalf("exactly the owned reminder is healed: n=%d err=%v", n, err)
	}
	got := map[string]string{}
	for _, id := range []string{"old-sched", "manifest-cron", "no-owner"} {
		tr, _ := st.GetTrigger(ctx, id)
		got[id] = tr.BoundUserID
	}
	if got["old-sched"] != "user-1" || got["manifest-cron"] != "" || got["no-owner"] != "" {
		t.Fatalf("an ownerless or manifest cron never starts ticking by itself: %v", got)
	}
	crons, _ := loadCronsFromDB(ctx, st)
	if len(crons) != 1 {
		t.Fatalf("the healed reminder is re-armed at boot: %d", len(crons))
	}
}
