package store

import (
	"context"
	"sort"
	"time"
)

type Percentiles struct {
	P50 int64 `json:"p50"`
	P95 int64 `json:"p95"`
	Max int64 `json:"max"`
}

type Metrics struct {
	AppID       string           `json:"app_id,omitempty"`
	Window      string           `json:"window"`
	Since       time.Time        `json:"since"`
	Jobs        Counts           `json:"jobs"`
	Runs        int64            `json:"runs"`
	ByOutcome   map[string]int64 `json:"by_outcome"`
	OK          int64            `json:"ok"`
	Failed      int64            `json:"failed"`
	SuccessRate float64          `json:"success_rate"`
	DurationMs  Percentiles      `json:"duration_ms"`
}

const metricsRunCap = 5000

func (s *Store) MetricsWindow(ctx context.Context, appID string, since time.Time) (Metrics, error) {
	m := Metrics{AppID: appID, Since: since, ByOutcome: map[string]int64{}}

	backlog := s.db.WithContext(ctx).Model(&Job{}).Where("state IN ?", []JobState{JobPending, JobLeased})
	if appID != "" {
		backlog = backlog.Where("app_id = ?", appID)
	}
	var brows []struct {
		State JobState
		N     int64
	}
	if err := backlog.Select("state, count(*) as n").Group("state").Scan(&brows).Error; err != nil {
		return Metrics{}, err
	}
	for _, r := range brows {
		switch r.State {
		case JobPending:
			m.Jobs.Pending = r.N
		case JobLeased:
			m.Jobs.Leased = r.N
		}
	}

	completed := s.db.WithContext(ctx).Model(&Job{}).Where("state IN ? AND created_at >= ?", []JobState{JobDone, JobFailed}, since)
	if appID != "" {
		completed = completed.Where("app_id = ?", appID)
	}
	var crows []struct {
		State JobState
		N     int64
	}
	if err := completed.Select("state, count(*) as n").Group("state").Scan(&crows).Error; err != nil {
		return Metrics{}, err
	}
	for _, r := range crows {
		switch r.State {
		case JobDone:
			m.Jobs.Done = r.N
		case JobFailed:
			m.Jobs.Failed = r.N
		}
	}

	runs := s.db.WithContext(ctx).Model(&Run{}).Where("started_at >= ?", since)
	if appID != "" {
		runs = runs.Where("app_id = ?", appID)
	}
	var orows []struct {
		Outcome string
		N       int64
	}
	if err := runs.Select("outcome, count(*) as n").Group("outcome").Scan(&orows).Error; err != nil {
		return Metrics{}, err
	}
	for _, r := range orows {
		m.ByOutcome[r.Outcome] = r.N
		m.Runs += r.N
		switch r.Outcome {
		case "ok", "pushed":
			m.OK += r.N
		case "failed":
			m.Failed += r.N
		}
	}
	if denom := m.OK + m.Failed; denom > 0 {
		m.SuccessRate = float64(m.OK) / float64(denom)
	}

	durs := s.db.WithContext(ctx).Model(&Run{}).
		Where("started_at >= ? AND duration_ms > 0", since)
	if appID != "" {
		durs = durs.Where("app_id = ?", appID)
	}
	var ds []int64
	if err := durs.Order("started_at desc").Limit(metricsRunCap).Pluck("duration_ms", &ds).Error; err != nil {
		return Metrics{}, err
	}
	m.DurationMs = percentiles(ds)
	return m, nil
}

func percentiles(ds []int64) Percentiles {
	if len(ds) == 0 {
		return Percentiles{}
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
	return Percentiles{
		P50: ds[pctIndex(len(ds), 50)],
		P95: ds[pctIndex(len(ds), 95)],
		Max: ds[len(ds)-1],
	}
}

func pctIndex(n, p int) int {
	if n == 0 {
		return 0
	}
	i := (p * n) / 100
	if i >= n {
		i = n - 1
	}
	return i
}

func (s *Store) DeadLetter(ctx context.Context, appID string, limit int) ([]Job, error) {
	return s.ListJobs(ctx, JobFilter{AppID: appID, State: JobFailed, Limit: limit})
}

type TriggerAlert struct {
	TriggerID  string     `json:"trigger_id"`
	AppID      string     `json:"app_id"`
	Provider   string     `json:"provider"`
	Adapter    string     `json:"adapter"`
	FailStreak int        `json:"fail_streak"`
	LastError  string     `json:"last_error,omitempty"`
	LastRun    *time.Time `json:"last_run,omitempty"`
}

const alertScanRuns = 20

func (s *Store) TriggerAlerts(ctx context.Context, minStreak int) ([]TriggerAlert, error) {
	if minStreak < 1 {
		minStreak = 1
	}
	trigs, err := s.AllTriggers(ctx, "", true)
	if err != nil {
		return nil, err
	}
	var out []TriggerAlert
	for _, t := range trigs {
		runs, err := s.ListRuns(ctx, RunFilter{TriggerID: t.ID, Limit: alertScanRuns})
		if err != nil {
			return nil, err
		}
		streak := 0
		var lastErr string
		var lastRun *time.Time
		for _, r := range runs {
			if r.Outcome != "failed" {
				break
			}
			if streak == 0 {
				lastErr = r.Error
				rt := r.StartedAt
				lastRun = &rt
			}
			streak++
		}
		if streak >= minStreak {
			out = append(out, TriggerAlert{
				TriggerID: t.ID, AppID: t.AppID, Provider: t.Provider, Adapter: t.Adapter,
				FailStreak: streak, LastError: lastErr, LastRun: lastRun,
			})
		}
	}
	return out, nil
}
