package quota

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/fluxrt/fluxrt/gateway/internal/db"
)

type planRecord struct {
	ID        string
	Name      string
	IsDefault bool
	Quota     *Definition
}

type userPlanRecord struct {
	UserID      string
	PlanID      string
	Override    *Definition
	Effective   *Definition
	ExtraUsage  []byte // raw extra_usage_def jsonb (for /v1/quota/me)
	OverrideRaw []byte // raw override_quota_def jsonb (for /v1/quota/me)
	HasOverride bool
	CachedAt    time.Time
}

// userEntry is what is known of one user's plan: the row as read (or its
// absence), and the limits computed from it for the plans of generation gen.
type userEntry struct {
	hasRow      bool
	planID      string
	override    *Definition
	extra       *Definition
	overrideRaw []byte
	extraRaw    []byte
	fetched     time.Time
	gen         uint64
	rec         userPlanRecord
	lastUsed    atomic.Int64
	refreshing  atomic.Bool
}

type Registry struct {
	pool *db.Pool

	mu          sync.RWMutex
	plans       map[string]*planRecord
	defaultID   string
	users       map[string]*userEntry
	gen         uint64
	reloading   atomic.Bool
	userTTL     time.Duration
	plansLoaded time.Time
	plansTTL    time.Duration

	// testProjectOwner resolves a project in test mode to its creator, whose
	// plan then applies (set by the engine).
	testProjectOwner func(id string) (string, bool)
}

func NewRegistry(pool *db.Pool, userTTL, plansTTL time.Duration) *Registry {
	if userTTL <= 0 {
		userTTL = 60 * time.Second
	}
	if plansTTL <= 0 {
		plansTTL = 5 * time.Minute
	}
	return &Registry{
		pool:     pool,
		plans:    make(map[string]*planRecord),
		users:    make(map[string]*userEntry),
		userTTL:  userTTL,
		plansTTL: plansTTL,
	}
}

// ensurePlansFresh loads the plans on the very first request only; after
// that a stale catalogue is served while one background reload runs.
func (r *Registry) ensurePlansFresh(ctx context.Context) error {
	r.mu.RLock()
	loaded := r.plansLoaded
	r.mu.RUnlock()
	if loaded.IsZero() {
		return r.ReloadPlans(ctx)
	}
	if time.Since(loaded) >= r.plansTTL && r.reloading.CompareAndSwap(false, true) {
		go func() {
			defer r.reloading.Store(false)
			bctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = r.ReloadPlans(bctx)
		}()
	}
	return nil
}

func (r *Registry) ReloadPlans(ctx context.Context) error {
	rows, err := r.pool.Query(ctx, `
		SELECT id, name, is_default, COALESCE(quota_def, '{}'::jsonb)
		FROM gateway_plans
		WHERE archived_at IS NULL
	`)
	if err != nil {
		return fmt.Errorf("quota: load plans: %w", err)
	}
	defer rows.Close()

	plans := make(map[string]*planRecord, 16)
	var def string
	for rows.Next() {
		var id, name string
		var isDef bool
		var quotaBytes []byte
		if err := rows.Scan(&id, &name, &isDef, &quotaBytes); err != nil {
			return err
		}
		q, perr := ParseDefinition(quotaBytes)
		if perr != nil {
			return perr
		}
		plans[id] = &planRecord{ID: id, Name: name, IsDefault: isDef, Quota: q}
		if isDef {
			def = id
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	r.mu.Lock()
	r.plans = plans
	r.defaultID = def
	r.plansLoaded = time.Now()
	r.gen++
	r.mu.Unlock()
	return nil
}

// InvalidateUser drops a single user's cached plan resolution so the
// next ResolveForUser hits the DB. Called by the cluster_sync listener
// on user_plan:USER_ID NOTIFY events + by the admin write handlers
// synchronously after a PUT/DELETE on the user's row (so the local
// instance doesn't have to wait for the NOTIFY round-trip).
//
// Without this, ResolveForUser keeps returning the old cached plan
// for up to userTTL (60 s by default), which means admin updates
// silently no-op for a full minute on the instance that served them
// — the user-visible symptom of "quota update doesn't take effect".
func (r *Registry) InvalidateUser(userID string) {
	if userID == "" {
		return
	}
	r.mu.Lock()
	delete(r.users, userID)
	r.mu.Unlock()
}

// InvalidateAllUsers drops EVERY cached user-plan resolution. Used
// when a plan definition changes (PUT /admin/quota/plans/{id}) — we
// don't know which users are assigned to it without a DB query, so
// wiping the cache is cheaper than discriminating.
func (r *Registry) InvalidateAllUsers() {
	r.mu.Lock()
	r.users = make(map[string]*userEntry)
	r.mu.Unlock()
}

// Sweep forgets the users not seen for maxIdle and returns how many.
func (r *Registry) Sweep(maxIdle time.Duration) int {
	cutoff := time.Now().Add(-maxIdle).UnixNano()
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for id, e := range r.users {
		if e.lastUsed.Load() < cutoff {
			delete(r.users, id)
			n++
		}
	}
	return n
}

func (r *Registry) ResolveForUser(ctx context.Context, userID string) (*Definition, string, error) {
	// A live project has no plan, not even the default one: it pays every call
	// on its own balance. A project in test mode runs on its creator's plan.
	if IsProjectIdentity(userID) {
		owner, ok := "", false
		if r.testProjectOwner != nil {
			owner, ok = r.testProjectOwner(userID)
		}
		if !ok {
			return nil, "", nil
		}
		userID = owner
	}
	if err := r.ensurePlansFresh(ctx); err != nil {
		return nil, "", err
	}

	now := time.Now()
	r.mu.RLock()
	e := r.users[userID]
	gen := r.gen
	r.mu.RUnlock()
	if e == nil {
		fresh, err := r.fetchUser(ctx, userID)
		if err != nil {
			// The database failed: answer as for a user without a row (the
			// default plan) and keep nothing, so the next request reads again.
			r.mu.Lock()
			rec := r.effectiveLocked(userID, &userEntry{fetched: now})
			r.mu.Unlock()
			return rec.Effective, rec.PlanID, nil
		}
		r.mu.Lock()
		if cur := r.users[userID]; cur != nil && !cur.fetched.Before(fresh.fetched) {
			e = cur
		} else {
			r.users[userID] = fresh
			e = fresh
		}
		r.mu.Unlock()
	} else if now.Sub(e.fetched) >= r.userTTL && e.refreshing.CompareAndSwap(false, true) {
		go r.refreshUser(userID, e)
	}
	e.lastUsed.Store(now.UnixNano())
	if e.gen != gen {
		r.mu.Lock()
		if e.gen != r.gen {
			e.rec = r.effectiveLocked(userID, e)
			e.gen = r.gen
		}
		r.mu.Unlock()
	}
	r.mu.RLock()
	rec := e.rec
	r.mu.RUnlock()
	return rec.Effective, rec.PlanID, nil
}

// fetchUser reads the user's plan row; no row is a valid answer, kept too.
func (r *Registry) fetchUser(ctx context.Context, userID string) (*userEntry, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT plan_id, COALESCE(override_quota_def, '{}'::jsonb),
		       COALESCE(extra_usage_def, '{}'::jsonb)
		FROM gateway_user_plans
		WHERE user_id = $1
	`, userID)
	e := &userEntry{fetched: time.Now()}
	var overrideBytes, extraBytes []byte
	err := row.Scan(&e.planID, &overrideBytes, &extraBytes)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return nil, err
	default:
		e.hasRow = true
		e.overrideRaw, e.extraRaw = overrideBytes, extraBytes
		if len(overrideBytes) > 0 && string(overrideBytes) != "{}" {
			if ov, oerr := ParseDefinition(overrideBytes); oerr == nil {
				e.override = ov
			}
		}
		if len(extraBytes) > 0 && string(extraBytes) != "{}" {
			if ex, eerr := ParseDefinition(extraBytes); eerr == nil {
				e.extra = ex
			}
		}
	}
	r.mu.Lock()
	e.rec = r.effectiveLocked(userID, e)
	e.gen = r.gen
	r.mu.Unlock()
	return e, nil
}

func (r *Registry) refreshUser(userID string, old *userEntry) {
	defer old.refreshing.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	fresh, err := r.fetchUser(ctx, userID)
	if err != nil {
		return
	}
	fresh.lastUsed.Store(old.lastUsed.Load())
	r.mu.Lock()
	if r.users[userID] == old {
		r.users[userID] = fresh
	}
	r.mu.Unlock()
}

// effectiveLocked computes the user's limits from the current plans.
func (r *Registry) effectiveLocked(userID string, e *userEntry) userPlanRecord {
	planID := e.planID
	if !e.hasRow {
		planID = r.defaultID
	}
	plan, ok := r.plans[planID]
	if !ok && r.defaultID != "" {
		plan, planID = r.plans[r.defaultID], r.defaultID
	}
	if plan == nil {
		return userPlanRecord{UserID: userID, CachedAt: e.fetched}
	}
	effective := plan.Quota
	if e.override != nil {
		effective = mergeDefs(plan.Quota, e.override)
	}
	if e.extra != nil {
		effective = addExtraUsage(effective, e.extra)
	}
	return userPlanRecord{
		UserID:      userID,
		PlanID:      planID,
		Effective:   effective,
		ExtraUsage:  e.extraRaw,
		OverrideRaw: e.overrideRaw,
		HasOverride: e.override != nil,
		CachedAt:    e.fetched,
	}
}

// UserPlanSnapshot returns the cached user_plan info for /v1/quota/me +
// /admin/quota/users/{id} without hitting the DB. Falls through to a fresh
// resolve when the cache is cold or expired.
func (r *Registry) UserPlanSnapshot(ctx context.Context, userID string) (effective *Definition, planID string, hasOverride bool, overrideRaw, extraUsageRaw []byte) {
	_, _, _ = r.ResolveForUser(ctx, userID)
	r.mu.RLock()
	defer r.mu.RUnlock()
	if e, ok := r.users[userID]; ok && e.rec.Effective != nil {
		u := e.rec
		return u.Effective, u.PlanID, u.HasOverride, u.OverrideRaw, u.ExtraUsage
	}
	return nil, "", false, nil, nil
}

func mergeDefs(base, override *Definition) *Definition {
	if base == nil {
		return override
	}
	if override == nil {
		return base
	}
	out := *base
	if override.Requests != nil {
		out.Requests = mergeMetric(out.Requests, override.Requests)
	}
	if override.TokensTotal != nil {
		out.TokensTotal = mergeMetric(out.TokensTotal, override.TokensTotal)
	}
	if override.TokensInput != nil {
		out.TokensInput = mergeMetric(out.TokensInput, override.TokensInput)
	}
	if override.TokensOutput != nil {
		out.TokensOutput = mergeMetric(out.TokensOutput, override.TokensOutput)
	}
	if override.CostUSD != nil {
		out.CostUSD = mergeMetric(out.CostUSD, override.CostUSD)
	}
	if override.Messages != nil {
		out.Messages = mergeMetric(out.Messages, override.Messages)
	}
	if override.AudioSeconds != nil {
		out.AudioSeconds = mergeMetric(out.AudioSeconds, override.AudioSeconds)
	}
	if override.Transcriptions != nil {
		out.Transcriptions = mergeMetric(out.Transcriptions, override.Transcriptions)
	}
	return &out
}

func mergeMetric(base, override *Metric) *Metric {
	if base == nil {
		return override
	}
	if override == nil {
		return base
	}
	out := *base
	if override.PerMinute != nil {
		out.PerMinute = override.PerMinute
	}
	if override.PerHour != nil {
		out.PerHour = override.PerHour
	}
	if override.PerDay != nil {
		out.PerDay = override.PerDay
	}
	if override.PerWeek != nil {
		out.PerWeek = override.PerWeek
	}
	if override.PerMonth != nil {
		out.PerMonth = override.PerMonth
	}
	if override.PerCycle != nil {
		out.PerCycle = override.PerCycle
	}
	return &out
}

// addExtraUsage adds a per-user overage grant (gateway_user_plans.extra_usage_def)
// ON TOP of the plan+override limit, additively - unlike mergeDefs (which
// REPLACES a rule when the override defines one), an extra-usage rule
// increases the existing limit for that metric/window. A window the base
// definition doesn't cap at all is left uncapped: granting extra capacity
// must never introduce a new ceiling where none existed.
func addExtraUsage(base, extra *Definition) *Definition {
	if extra == nil {
		return base
	}
	if base == nil {
		base = &Definition{}
	}
	out := *base
	out.Requests = addExtraMetric(out.Requests, extra.Requests)
	out.TokensTotal = addExtraMetric(out.TokensTotal, extra.TokensTotal)
	out.TokensInput = addExtraMetric(out.TokensInput, extra.TokensInput)
	out.TokensOutput = addExtraMetric(out.TokensOutput, extra.TokensOutput)
	out.CostUSD = addExtraMetric(out.CostUSD, extra.CostUSD)
	out.Messages = addExtraMetric(out.Messages, extra.Messages)
	out.AudioSeconds = addExtraMetric(out.AudioSeconds, extra.AudioSeconds)
	out.Transcriptions = addExtraMetric(out.Transcriptions, extra.Transcriptions)
	return &out
}

func addExtraMetric(base, extra *Metric) *Metric {
	if extra == nil {
		return base
	}
	if base == nil {
		// Nothing capped this metric at all - stay uncapped rather than
		// introduce a brand-new ceiling the extra grant never intended.
		return base
	}
	out := *base
	out.PerMinute = addExtraRule(out.PerMinute, extra.PerMinute)
	out.PerHour = addExtraRule(out.PerHour, extra.PerHour)
	out.PerDay = addExtraRule(out.PerDay, extra.PerDay)
	out.PerWeek = addExtraRule(out.PerWeek, extra.PerWeek)
	out.PerMonth = addExtraRule(out.PerMonth, extra.PerMonth)
	out.PerCycle = addExtraRule(out.PerCycle, extra.PerCycle)
	return &out
}

func addExtraRule(base, extra *Rule) *Rule {
	if extra == nil || extra.Limit <= 0 {
		return base
	}
	if base == nil {
		// Base has no cap for this window - leave it uncapped.
		return base
	}
	out := *base
	out.Limit += extra.Limit
	return &out
}
