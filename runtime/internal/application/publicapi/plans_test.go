package publicapi

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func newPlanStore(t *testing.T) (*Store, *models.PublicProject) {
	t.Helper()
	s := newTestStore(t)
	if err := s.db.AutoMigrate(&models.PublicPlan{}, &models.PublicUsage{}); err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := s.db.DB()
	sqlDB.SetMaxOpenConns(1)
	return s, enabledProject(t, s, "user:a")
}

func setQuota(t *testing.T, s *Store, p *models.PublicProject, q QuotaSettings) *models.PublicProject {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"quota": q})
	msg := json.RawMessage(raw)
	p, err := s.UpdateProject(context.Background(), "user:a", p.ID, ProjectPatch{Settings: &msg})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestWindowsFollowTheProjectsCalendar(t *testing.T) {
	paris, _ := time.LoadLocation("Europe/Paris")
	// 23:30 UTC on Oct 10 is already Oct 11 in Paris.
	now := time.Date(2026, 10, 10, 23, 30, 0, 0, time.UTC)
	if w, r := Window(PeriodDay, now, paris); w != "2026-10-11" || !r.Equal(time.Date(2026, 10, 12, 0, 0, 0, 0, paris)) {
		t.Errorf("day: %s %s", w, r)
	}
	if w, r := Window(PeriodWeek, now, paris); w != "2026-W41" || !r.Equal(time.Date(2026, 10, 12, 0, 0, 0, 0, paris)) {
		t.Errorf("week (Sunday the 11th ends it): %s %s", w, r)
	}
	if w, r := Window(PeriodMonth, time.Date(2026, 12, 31, 12, 0, 0, 0, paris), paris); w != "2026-12" || !r.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, paris)) {
		t.Errorf("month: %s %s", w, r)
	}
	if w, r := Window(PeriodLifetime, now, paris); w != "all" || !r.IsZero() {
		t.Errorf("lifetime: %s %s", w, r)
	}
	// The night clocks go back (Oct 25, 2026): the day still ends at local midnight.
	if _, r := Window(PeriodDay, time.Date(2026, 10, 25, 12, 0, 0, 0, paris), paris); !r.Equal(time.Date(2026, 10, 26, 0, 0, 0, 0, paris)) {
		t.Errorf("DST day end: %s", r)
	}
}

func TestPlansAreTheCreatorsOwn(t *testing.T) {
	s, p := newPlanStore(t)
	ctx := context.Background()
	if _, err := s.SavePlan(ctx, "user:a", p.ID, Plan{Key: "free", Name: "Découverte", Limits: []Limit{{CounterMessages, 2, PeriodDay}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SavePlan(ctx, "user:a", p.ID, Plan{Key: "pro", Name: "Pro", Features: map[string]any{"export_pdf": true, "max_photos": 20.0}}); err != nil {
		t.Fatal(err)
	}
	plans, _ := s.PlansOf(ctx, p.ID)
	if len(plans) != 2 || !plans[0].IsDefault || plans[1].IsDefault {
		t.Fatalf("the first plan is the default: %+v", plans)
	}
	if _, err := s.SavePlan(ctx, "user:b", p.ID, Plan{Key: "x", Name: "X"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("another owner saved a plan: %v", err)
	}
	for _, bad := range []Plan{
		{Key: "Pro!", Name: "x"},
		{Key: "ok", Name: ""},
		{Key: "ok", Name: "x", Limits: []Limit{{"unknown_counter", 1, PeriodDay}}},
		{Key: "ok", Name: "x", Limits: []Limit{{CounterMessages, -1, PeriodDay}}},
		{Key: "ok", Name: "x", Limits: []Limit{{CounterMessages, 1, "hour"}}},
		{Key: "ok", Name: "x", Features: map[string]any{"a": map[string]any{}}},
	} {
		if _, err := s.SavePlan(ctx, "user:a", p.ID, bad); !errors.Is(err, ErrBadInput) {
			t.Errorf("bad plan accepted: %+v (%v)", bad, err)
		}
	}
	if err := s.DeletePlan(ctx, "user:a", p.ID, "free"); !errors.Is(err, ErrBadInput) {
		t.Errorf("the default was deleted while another plan exists: %v", err)
	}
	if _, err := s.SavePlan(ctx, "user:a", p.ID, Plan{Key: "pro", Name: "Pro", IsDefault: true}); err != nil {
		t.Fatal(err)
	}
	plans, _ = s.PlansOf(ctx, p.ID)
	if plans[0].IsDefault || !plans[1].IsDefault {
		t.Errorf("marking pro the default did not move it: %+v", plans)
	}
}

func TestLimitsAreEnforcedPerPersonAndForTheProject(t *testing.T) {
	s, p := newPlanStore(t)
	ctx := context.Background()
	now := time.Date(2026, 10, 10, 9, 0, 0, 0, time.UTC)
	_, _ = s.SavePlan(ctx, "user:a", p.ID, Plan{Key: "free", Name: "Free", Limits: []Limit{{CounterMessages, 2, PeriodDay}, {CounterMessages, 3, PeriodMonth}}})
	_, _ = s.SavePlan(ctx, "user:a", p.ID, Plan{Key: "pro", Name: "Pro"})
	awa, _ := s.EnsureEndUser(ctx, p.ID, "awa", UserToken, "")

	use := func(u *models.PublicEndUser, at time.Time) *Block {
		t.Helper()
		fresh, _ := s.EndUserByID(ctx, p.ID, u.ID)
		b, err := s.Consume(ctx, p, fresh, CounterMessages, 1, at)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if use(awa, now) != nil || use(awa, now) != nil {
		t.Fatal("the first two messages are refused")
	}
	b := use(awa, now)
	if b == nil || b.Scope != "user" || b.Period != PeriodDay || b.Limit != 2 || b.Plan != "free" {
		t.Fatalf("third message today: %+v", b)
	}
	if use(awa, now.Add(24*time.Hour)) != nil {
		t.Fatal("next day refused")
	}
	if b := use(awa, now.Add(48*time.Hour)); b == nil || b.Period != PeriodMonth {
		t.Fatalf("fourth this month: %+v", b)
	}

	// Pro: unlimited. A personal exception tightens it for Awa alone.
	until := now.Add(72 * time.Hour)
	if err := s.SetEndUserPlan(ctx, p.ID, awa.ID, "pro", &until); err != nil {
		t.Fatal(err)
	}
	if use(awa, now.Add(48*time.Hour)) != nil {
		t.Fatal("pro is refused")
	}
	_ = s.SetEndUserLimits(ctx, p.ID, awa.ID, []Limit{{CounterMessages, 4, PeriodMonth}})
	if b := use(awa, now.Add(48*time.Hour)); b == nil || b.Limit != 4 {
		t.Fatalf("exception not applied: %+v", b)
	}
	_ = s.SetEndUserLimits(ctx, p.ID, awa.ID, nil)
	// The temporary plan ended: back to free, whose month is used up.
	if b := use(awa, now.Add(96*time.Hour)); b == nil || b.Plan != "free" {
		t.Fatalf("ended plan still applies: %+v", b)
	}
	if err := s.SetEndUserPlan(ctx, p.ID, awa.ID, "gold", nil); !errors.Is(err, ErrPlanNotFound) {
		t.Errorf("unknown plan set: %v", err)
	}

	// The project ceiling stops everyone, whatever their plan.
	p = setQuota(t, s, p, QuotaSettings{ProjectLimits: []Limit{{CounterMessages, 8, PeriodMonth}}})
	ben, _ := s.EnsureEndUser(ctx, p.ID, "ben", UserToken, "")
	_ = s.SetEndUserPlan(ctx, p.ID, ben.ID, "pro", nil)
	var last *Block
	for i := 0; i < 10 && last == nil; i++ {
		last = use(ben, now)
	}
	if last == nil || last.Scope != "project" || last.Limit != 8 {
		t.Fatalf("project ceiling: %+v", last)
	}
	ben, _ = s.EndUserByID(ctx, p.ID, ben.ID)
	view, _ := s.UserPlan(ctx, p, ben, now)
	if view.Plan != "pro" || len(view.Usage) != 2 || view.Usage[0].Used != 4 || view.Usage[0].Limit != nil {
		t.Errorf("view: %+v", view)
	}
}

func TestConcurrentUsesNeverGoOverALimit(t *testing.T) {
	s, p := newPlanStore(t)
	ctx := context.Background()
	_, _ = s.SavePlan(ctx, "user:a", p.ID, Plan{Key: "free", Name: "Free", Limits: []Limit{{CounterMessages, 10, PeriodDay}}})
	u, _ := s.EnsureEndUser(ctx, p.ID, "c", UserToken, "")
	now := time.Now()
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, err := s.Consume(ctx, p, u, CounterMessages, 1, now)
			if err == nil && b == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 10 {
		t.Fatalf("%d uses accepted for a limit of 10", ok)
	}
}

func TestQuotaSettingsAreChecked(t *testing.T) {
	for _, raw := range []string{
		`{"quota":{"timezone":"Mars/Olympus"}}`,
		`{"quota":{"project_limits":[{"counter":"messages","amount":5,"period":"century"}]}}`,
	} {
		if validSettings(json.RawMessage(raw)) {
			t.Errorf("accepted %s", raw)
		}
	}
	if !validSettings(json.RawMessage(`{"quota":{"timezone":"Africa/Douala","project_limits":[{"counter":"messages","amount":5000,"period":"day"}]}}`)) {
		t.Error("a valid quota was refused")
	}
}
