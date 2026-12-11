package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/tidert/tidert/runtime/internal/application/background/adapter"
	"github.com/tidert/tidert/runtime/internal/application/background/store"
)

func opsStore(t *testing.T) *store.Store {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "ops.db") + "?_pragma=busy_timeout(5000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	st := store.New(db)
	if err := st.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return st
}

func opsServer(t *testing.T, st *store.Store, token string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.StripPrefix("/ops", opsRoutes(st, OpsConfig{Token: token})))
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, url, token string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return do(t, req)
}

func post(t *testing.T, url, token string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return do(t, req)
}

func do(t *testing.T, req *http.Request) (int, map[string]any) {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return resp.StatusCode, m
}

func TestOps_ListAndGetTriggers(t *testing.T) {
	st := opsStore(t)
	ctx := context.Background()
	_ = st.UpsertTrigger(ctx, &store.Trigger{ID: "t1", AppID: "app", Provider: "tg", Adapter: "telegram", Enabled: true})
	_ = st.UpsertTrigger(ctx, &store.Trigger{ID: "t2", AppID: "app", Provider: "c", Adapter: "cron", Enabled: false,
		ConfigJSON: `{"schedule":"* * * * *"}`})
	_ = st.RecordRun(ctx, store.Run{ID: "r1", JobID: "j1", AppID: "app", TriggerID: "t1", Outcome: "ok", StartedAt: time.Now().UTC()})
	srv := opsServer(t, st, "")

	code, body := get(t, srv.URL+"/ops/triggers", "")
	if code != 200 || body["count"].(float64) != 2 {
		t.Fatalf("list: code=%d body=%v", code, body)
	}

	code, body = get(t, srv.URL+"/ops/triggers?enabled_only=true", "")
	if body["count"].(float64) != 1 {
		t.Fatalf("enabled_only: %v", body)
	}

	code, body = get(t, srv.URL+"/ops/triggers/t1", "")
	if code != 200 {
		t.Fatalf("detail: %d", code)
	}
	if _, ok := body["stats"]; !ok {
		t.Errorf("detail missing stats: %v", body)
	}
	if rr, ok := body["recent_runs"].([]any); !ok || len(rr) != 1 {
		t.Errorf("detail missing recent_runs: %v", body["recent_runs"])
	}

	code, body = get(t, srv.URL+"/ops/triggers/t2", "")
	if _, ok := body["next_run"]; !ok {
		t.Errorf("cron trigger should expose next_run: %v", body)
	}

	if code, _ = get(t, srv.URL+"/ops/triggers/ghost", ""); code != 404 {
		t.Errorf("unknown trigger want 404, got %d", code)
	}
}

func TestOps_EnableDisableTrigger(t *testing.T) {
	st := opsStore(t)
	_ = st.UpsertTrigger(context.Background(), &store.Trigger{ID: "t1", AppID: "app", Provider: "p", Adapter: "cron", Enabled: true})
	srv := opsServer(t, st, "")

	if code, _ := post(t, srv.URL+"/ops/triggers/t1/disable", ""); code != 200 {
		t.Fatalf("disable: %d", code)
	}
	got, _ := st.GetTrigger(context.Background(), "t1")
	if got.Enabled {
		t.Fatal("trigger should be disabled")
	}
	if code, _ := post(t, srv.URL+"/ops/triggers/ghost/enable", ""); code != 404 {
		t.Errorf("enable unknown want 404, got %d", code)
	}
}

// Test-only triggers arm for real (same live cron tick / webhook route as
// production, see ArmTestOnly) - a stale gate here used to refuse to ever
// re-enable one by hand, from back when they were inert. That's the bug: the
// dashboard's "Arm" button on a test-only trigger must succeed, same as any
// other trigger.
func TestOps_EnableTrigger_TestOnlySucceeds(t *testing.T) {
	st := opsStore(t)
	ctx := context.Background()
	cfgJSON := `{"app_id":"app","provider":"p","adapter":"cron","schedule":"* * * * *","activation":{"Agent":"main","Session":"per_event"}}`
	_ = st.UpsertTrigger(ctx, &store.Trigger{ID: "t1", AppID: "app", Provider: "p", Adapter: "cron", Enabled: false, TestOnly: true, ConfigJSON: cfgJSON})

	var rearmed []CreateTriggerRequest
	rearm := func(_ context.Context, req CreateTriggerRequest) (store.Trigger, error) {
		rearmed = append(rearmed, req)
		return store.Trigger{ID: "t1", AppID: req.AppID, Provider: req.Provider, Adapter: req.Adapter, Enabled: true, TestOnly: req.TestOnly}, nil
	}
	srv := httptest.NewServer(http.StripPrefix("/ops", opsRoutes(st, OpsConfig{Rearm: rearm})))
	t.Cleanup(srv.Close)

	code, body := post(t, srv.URL+"/ops/triggers/t1/enable", "")
	if code != 200 {
		t.Fatalf("enabling a test-only trigger by hand must succeed, got %d %v", code, body)
	}

	// The whole point of the fix: enable must actually re-arm the trigger
	// against the live adapter, not just flip a DB flag the intake path
	// never consults - the old bug returned 200 (via SetTriggerEnabled)
	// without this call, so the trigger stayed dead until a restart.
	if len(rearmed) != 1 {
		t.Fatalf("enable must call rearm exactly once, got %d calls", len(rearmed))
	}
	if got := rearmed[0]; got.AppID != "app" || got.Provider != "p" || got.Adapter != "cron" || got.Schedule != "* * * * *" || !got.TestOnly {
		t.Errorf("rearm request reconstructed wrong from the stored trigger config: %+v", got)
	}

	if code, _ := post(t, srv.URL+"/ops/triggers/t1/disable", ""); code != 200 {
		t.Fatalf("disable of a test-only trigger should still succeed, got %d", code)
	}
}

// Re-enabling a previously-disarmed (non-test) trigger must also go through
// rearm, not just SetTriggerEnabled - the live adapter (e.g. the cron
// ticker) was told to Disarm on the way out and has no other path back in.
func TestOps_EnableTrigger_ReArmsProductionTrigger(t *testing.T) {
	st := opsStore(t)
	ctx := context.Background()
	cfgJSON := `{"app_id":"app","provider":"p","adapter":"cron","schedule":"0 9 * * *","activation":{"Agent":"main","Session":"per_event"}}`
	_ = st.UpsertTrigger(ctx, &store.Trigger{ID: "t1", AppID: "app", Provider: "p", Adapter: "cron", Enabled: false, TestOnly: false, ConfigJSON: cfgJSON})

	var rearmed int
	rearm := func(_ context.Context, req CreateTriggerRequest) (store.Trigger, error) {
		rearmed++
		return store.Trigger{ID: "t1", AppID: req.AppID, Provider: req.Provider, Adapter: req.Adapter, Enabled: true}, nil
	}
	srv := httptest.NewServer(http.StripPrefix("/ops", opsRoutes(st, OpsConfig{Rearm: rearm})))
	t.Cleanup(srv.Close)

	if code, body := post(t, srv.URL+"/ops/triggers/t1/enable", ""); code != 200 {
		t.Fatalf("enable: %d %v", code, body)
	}
	if rearmed != 1 {
		t.Fatalf("expected rearm to be called once, got %d", rearmed)
	}
	// The seeded row was paused (Enabled=false). Enable must flip it to true
	// BEFORE rearming - the production rearm path preserves a paused row, so
	// without the pre-flip the switch stayed stuck off no matter what.
	got, gerr := st.GetTrigger(ctx, "t1")
	if gerr != nil {
		t.Fatalf("get after enable: %v", gerr)
	}
	if !got.Enabled {
		t.Fatal("enable must un-pause the stored row (Enabled=true); it stayed disabled, so the dashboard switch is stuck off")
	}
}

// enable without a Rearm wired must fail loudly (501), not silently pretend
// success by flipping a DB flag with no live effect.
func TestOps_EnableTrigger_NoRearmConfigured(t *testing.T) {
	st := opsStore(t)
	_ = st.UpsertTrigger(context.Background(), &store.Trigger{ID: "t1", AppID: "app", Provider: "p", Adapter: "cron",
		ConfigJSON: `{"app_id":"app","provider":"p","adapter":"cron"}`})
	srv := opsServer(t, st, "")

	if code, _ := post(t, srv.URL+"/ops/triggers/t1/enable", ""); code != 501 {
		t.Fatalf("enable with no rearm configured should fail loudly, got %d", code)
	}
}

func TestOps_JobsAndRuns(t *testing.T) {
	st := opsStore(t)
	ctx := context.Background()
	j, _, _ := st.Enqueue(ctx, store.NewJob{AppID: "app", TriggerID: "t1", DedupKey: "d1", Payload: []byte(`{}`)})
	_ = st.RecordRun(ctx, store.Run{ID: "r1", JobID: j.ID, AppID: "app", TriggerID: "t1", Outcome: "ok", StartedAt: time.Now().UTC()})
	srv := opsServer(t, st, "")

	code, body := get(t, srv.URL+"/ops/jobs?app=app", "")
	if code != 200 || body["count"].(float64) != 1 {
		t.Fatalf("list jobs: %v", body)
	}

	code, body = get(t, srv.URL+"/ops/jobs/"+j.ID, "")
	if code != 200 {
		t.Fatalf("job detail: %d", code)
	}
	if runs, ok := body["runs"].([]any); !ok || len(runs) != 1 {
		t.Errorf("job detail missing runs: %v", body["runs"])
	}

	code, body = get(t, srv.URL+"/ops/runs?outcome=ok", "")
	if body["count"].(float64) != 1 {
		t.Fatalf("runs filter: %v", body)
	}
	if code, _ = get(t, srv.URL+"/ops/jobs/ghost", ""); code != 404 {
		t.Errorf("unknown job want 404, got %d", code)
	}
}

func TestOps_ReplayJob(t *testing.T) {
	st := opsStore(t)
	ctx := context.Background()
	j, _, _ := st.Enqueue(ctx, store.NewJob{AppID: "app", DedupKey: "d1", Payload: []byte(`{}`)})
	claimed, _ := st.Claim(ctx, 1, time.Minute)
	tok := ""
	if len(claimed) > 0 {
		tok = claimed[0].ClaimToken
	}
	_ = st.Fail(ctx, j.ID, "boom", 0, tok)
	srv := opsServer(t, st, "")

	if code, _ := post(t, srv.URL+"/ops/jobs/"+j.ID+"/replay", ""); code != 200 {
		t.Fatalf("replay: %d", code)
	}
	got, _ := st.Get(ctx, j.ID)
	if got.State != store.JobPending {
		t.Fatalf("replayed job should be pending, got %s", got.State)
	}

	if code, _ := post(t, srv.URL+"/ops/jobs/"+j.ID+"/replay", ""); code != 409 {
		t.Errorf("replay pending want 409, got %d", code)
	}
}

func postBody(t *testing.T, url, token, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return do(t, req)
}

func TestOps_CreateTriggerRuntime(t *testing.T) {
	st := opsStore(t)
	var got CreateTriggerRequest
	rearm := func(ctx context.Context, req CreateTriggerRequest) (store.Trigger, error) {
		got = req
		tr := store.Trigger{ID: "rt1", AppID: req.AppID, Provider: req.Provider, Adapter: "cron",
			Enabled: true, ConfigJSON: `{"schedule":"` + req.Schedule + `"}`}
		_ = st.UpsertTrigger(ctx, &tr)
		return tr, nil
	}
	srv := httptest.NewServer(http.StripPrefix("/ops", opsRoutes(st, OpsConfig{Rearm: rearm})))
	t.Cleanup(srv.Close)

	code, resp := postBody(t, srv.URL+"/ops/triggers", "",
		`{"app_id":"a","provider":"nightly","adapter":"cron","schedule":"0 9 * * *","message":"daily report"}`)
	if code != 201 {
		t.Fatalf("create trigger: code=%d body=%v", code, resp)
	}
	if got.Provider != "nightly" || got.Schedule != "0 9 * * *" || got.Message != "daily report" {
		t.Fatalf("Rearm received wrong request: %+v", got)
	}
	if resp["armed"] != true {
		t.Errorf("response should report armed: %v", resp)
	}
	if _, ok := resp["next_run"]; !ok {
		t.Errorf("a cron trigger response should carry next_run: %v", resp)
	}

	if code, _ := postBody(t, srv.URL+"/ops/triggers", "", `{"adapter":"cron"}`); code != 400 {
		t.Errorf("missing fields want 400, got %d", code)
	}
}

func TestOps_CreateTriggerNotImplemented(t *testing.T) {
	st := opsStore(t)
	srv := opsServer(t, st, "")
	if code, _ := postBody(t, srv.URL+"/ops/triggers", "",
		`{"app_id":"a","provider":"p","adapter":"cron","schedule":"* * * * *","message":"x"}`); code != 501 {
		t.Fatalf("without a Rearm hook, POST /ops/triggers should be 501, got %d", code)
	}
}

func TestOps_CreateAndListSchedule(t *testing.T) {
	st := opsStore(t)
	var got CreateTriggerRequest
	rearm := func(ctx context.Context, req CreateTriggerRequest) (store.Trigger, error) {
		got = req

		cfg := `{"app_id":"` + req.AppID + `","provider":"` + req.Provider +
			`","adapter":"cron","schedule":"` + req.Schedule +
			`","activation":{"Session":"` + req.Session + `","Owner":"` + req.Owner +
			`","Message":"` + req.Message + `","Reply":"` + req.Reply + `"}}`
		tr := store.Trigger{ID: "sch1", AppID: req.AppID, Provider: req.Provider, Adapter: "cron",
			Enabled: true, Kind: req.Kind, ConfigJSON: cfg}
		_ = st.UpsertTrigger(ctx, &tr)
		return tr, nil
	}
	srv := httptest.NewServer(http.StripPrefix("/ops", opsRoutes(st, OpsConfig{Rearm: rearm})))
	t.Cleanup(srv.Close)

	code, resp := postBody(t, srv.URL+"/ops/schedules", "",
		`{"app_id":"a","session_id":"sess-42","owner":"u1","schedule":"0 9 * * *","message":"daily digest","reply":"auto"}`)
	if code != 201 {
		t.Fatalf("create schedule: code=%d body=%v", code, resp)
	}
	if got.Kind != "schedule" || got.Session != "sess-42" || got.Owner != "u1" {
		t.Fatalf("Rearm got wrong schedule request: %+v", got)
	}
	if resp["session_id"] != "sess-42" || resp["schedule"] != "0 9 * * *" {
		t.Errorf("schedule view missing binding: %v", resp)
	}
	if _, ok := resp["next_run"]; !ok {
		t.Errorf("schedule should expose next_run: %v", resp)
	}

	_, list := get(t, srv.URL+"/ops/schedules?app=a", "")
	if list["count"].(float64) != 1 {
		t.Fatalf("schedule list: %v", list)
	}

	if code, _ := postBody(t, srv.URL+"/ops/schedules", "",
		`{"app_id":"a","schedule":"* * * * *","message":"x"}`); code != 400 {
		t.Errorf("missing session_id want 400, got %d", code)
	}
}

func TestOps_AuthToken(t *testing.T) {
	st := opsStore(t)
	_ = st.UpsertTrigger(context.Background(), &store.Trigger{ID: "t1", AppID: "app", Provider: "p", Adapter: "cron", Enabled: true})
	srv := opsServer(t, st, "s3cret")

	if code, _ := get(t, srv.URL+"/ops/triggers", ""); code != 401 {
		t.Errorf("no token want 401, got %d", code)
	}

	if code, _ := get(t, srv.URL+"/ops/triggers", "wrong"); code != 401 {
		t.Errorf("wrong token want 401, got %d", code)
	}

	if code, _ := get(t, srv.URL+"/ops/triggers", "s3cret"); code != 200 {
		t.Errorf("correct token want 200, got %d", code)
	}
}

func TestOps_FireTriggerEnqueuesTheJobProductionWouldHaveEnqueued(t *testing.T) {
	st := opsStore(t)
	ctx := context.Background()
	_ = st.UpsertTrigger(ctx, &store.Trigger{ID: "t-cron", AppID: "radar", Provider: "morning", Adapter: "cron", Enabled: true})
	srv := opsServer(t, st, "")

	code, body := post(t, srv.URL+"/ops/triggers/t-cron/fire", "")
	if code != 200 {
		t.Fatalf("firing an armed trigger by hand must work, got %d %v", code, body)
	}
	jobID, _ := body["job_id"].(string)
	if jobID == "" {
		t.Fatalf("the caller needs the job id to follow the run: %v", body)
	}

	job, err := st.Get(ctx, jobID)
	if err != nil {
		t.Fatalf("get job: %v", err)
	}
	if job.AppID != "radar" || job.TriggerID != "t-cron" || job.Provider != "morning" {
		t.Fatalf("the job must be addressed like the scheduler's own: %+v", job)
	}

	var ev adapter.Event
	if err := json.Unmarshal([]byte(job.PayloadJSON), &ev); err != nil {
		t.Fatalf("the processor decodes the payload as an adapter event: %v", err)
	}
	if ev.Adapter != "cron" || ev.Provider != "morning" {
		t.Fatalf("the event must claim the trigger's own identity, got %+v", ev)
	}
	if _, ok := ev.Payload["scheduled_for"]; !ok {
		t.Fatalf("a hand-fired cron must carry what the real cron carries: %+v", ev.Payload)
	}

	_, second := post(t, srv.URL+"/ops/triggers/t-cron/fire", "")
	if second["job_id"] == body["job_id"] {
		t.Fatal("two manual runs must be two jobs, or the second one is silently swallowed by dedup")
	}
}

func TestOps_FireTriggerRefusesWhatItCannotBuild(t *testing.T) {
	st := opsStore(t)
	_ = st.UpsertTrigger(context.Background(), &store.Trigger{ID: "t-x", AppID: "a", Provider: "p", Adapter: "smoke_signals"})
	srv := opsServer(t, st, "")

	if code, _ := post(t, srv.URL+"/ops/triggers/nope/fire", ""); code != 404 {
		t.Fatalf("firing a trigger that does not exist must 404, got %d", code)
	}
	if code, _ := post(t, srv.URL+"/ops/triggers/t-x/fire", ""); code != 400 {
		t.Fatalf("an adapter with no known event shape must be refused, got %d", code)
	}
}

func TestWindowSince_AcceptsDayUnitDashboardsActuallySend(t *testing.T) {
	base := time.Now()
	cases := map[string]time.Duration{
		"1h":  time.Hour,
		"24h": 24 * time.Hour,
		"7d":  7 * 24 * time.Hour,
		"30d": 30 * 24 * time.Hour,
		"":    24 * time.Hour, // default
	}
	for q, want := range cases {
		since, label := windowSince(q)
		got := base.Sub(since)
		diff := got - want
		if diff < 0 {
			diff = -diff
		}
		if diff > time.Second {
			t.Errorf("windowSince(%q): since ~%v ago, want ~%v ago (label=%q)", q, got, want, label)
		}
	}
	// Anything above the 30-day cap must clamp, not overflow into a huge window.
	since, _ := windowSince("90d")
	if base.Sub(since) > 30*24*time.Hour+time.Second {
		t.Fatalf("windowSince(90d) must clamp to 30 days")
	}
}
