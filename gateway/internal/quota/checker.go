package quota

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/tidert/tidert/gateway/internal/db"
	"github.com/tidert/tidert/gateway/internal/safego"
)

type Verdict struct {
	Allowed bool
	Reason  string
	Metric  string
	Window  string
	Limit   float64
	Current float64
	ResetAt time.Time
}

type Checker struct {
	pool     *db.Pool
	registry *Registry

	// verdict cache: stores last "allowed" verdict per user for a short TTL.
	// The remote DB roundtrip for the counter SELECTs costs ~50 ms on a
	// database link; caching the verdict for ~250 ms collapses bursts of
	// chats from the same user into a single check while keeping
	// enforcement essentially real-time.
	vcMu  sync.RWMutex
	vc    map[string]cachedVerdict
	vcTTL time.Duration
}

type cachedVerdict struct {
	verdict   Verdict
	expiresAt time.Time
}

func NewChecker(pool *db.Pool, registry *Registry) *Checker {
	return &Checker{
		pool:     pool,
		registry: registry,
		vc:       make(map[string]cachedVerdict),
		vcTTL:    250 * time.Millisecond,
	}
}

func (c *Checker) Check(ctx context.Context, userID string) (Verdict, error) {
	// Hot-path verdict cache: allowed verdicts are valid for a short TTL so
	// burst chats from the same user collapse to a single DB roundtrip.
	// Blocked verdicts are NOT cached: we want the next request to re-read
	// the counter once it gets past the limit so an external counter reset
	// (admin action, window rollover) is honoured immediately.
	now := time.Now()
	c.vcMu.RLock()
	if v, ok := c.vc[userID]; ok && now.Before(v.expiresAt) {
		c.vcMu.RUnlock()
		return v.verdict, nil
	}
	c.vcMu.RUnlock()

	def, _, err := c.registry.ResolveForUser(ctx, userID)
	if err != nil {
		return Verdict{Allowed: true}, fmt.Errorf("quota: registry: %w", err)
	}
	if def == nil {
		v := Verdict{Allowed: true}
		c.vcMu.Lock()
		c.vc[userID] = cachedVerdict{verdict: v, expiresAt: now.Add(c.vcTTL)}
		c.vcMu.Unlock()
		return v, nil
	}

	nowUTC := now.UTC()

	// Collect every (metric, window_key) pair the plan actually limits, then
	// fetch all current counters in a SINGLE query. Previously we did one
	// SELECT per (metric, window) — up to ~30 sequential round-trips per chat
	// against a remote DB, which on a 50 ms-latency link added ~1 s to every
	// gated request.
	type ruleKey struct {
		metric    string
		windowKey string
		winKey    string
		limit     float64
	}
	var ruleKeys []ruleKey
	for _, win := range Windows {
		for _, metricName := range enforcedMetrics {
			m := def.MetricByName(metricName)
			rule := m.RuleByWindow(win.Key)
			if rule == nil || rule.Limit <= 0 {
				continue
			}
			ruleKeys = append(ruleKeys, ruleKey{
				metric:    metricName,
				windowKey: BucketKey(metricName, win.Key, nowUTC),
				winKey:    win.Key,
				limit:     rule.Limit,
			})
		}
	}

	if len(ruleKeys) > 0 {
		windowKeys := make([]string, 0, len(ruleKeys))
		metrics := make([]string, 0, len(ruleKeys))
		for _, rk := range ruleKeys {
			windowKeys = append(windowKeys, rk.windowKey)
			metrics = append(metrics, rk.metric)
		}
		// metric IN (...) UNION window_key IN (...) keeps the index hits;
		// we then post-filter the cross-product in Go (cheap: typically
		// <30 rows back).
		current, ferr := c.fetchCounters(ctx, userID, metrics, windowKeys)
		if ferr != nil {
			return Verdict{Allowed: true}, fmt.Errorf("quota: fetch counters: %w", ferr)
		}
		for _, rk := range ruleKeys {
			v := current[counterKey(rk.metric, rk.windowKey)]
			if v >= rk.limit {
				return Verdict{
					Allowed: false,
					Reason:  "quota_exceeded",
					Metric:  rk.metric,
					Window:  rk.winKey,
					Limit:   rk.limit,
					Current: v,
					ResetAt: WindowResetAt(nowUTC, rk.winKey),
				}, nil
			}
		}
	}

	if def.ConcurrentSessions != nil && *def.ConcurrentSessions > 0 {
		var distinctSids int64
		_ = c.pool.QueryRow(ctx, `
			SELECT COUNT(DISTINCT external_sid)
			FROM gateway_usage_events
			WHERE user_id = $1
			  AND external_sid IS NOT NULL
			  AND created_at > NOW() - INTERVAL '30 minutes'
		`, userID).Scan(&distinctSids)
		if distinctSids >= int64(*def.ConcurrentSessions) {
			return Verdict{
				Allowed: false,
				Reason:  "concurrent_sessions_exceeded",
				Metric:  "concurrent_sessions",
				Window:  "rolling_30m",
				Limit:   float64(*def.ConcurrentSessions),
				Current: float64(distinctSids),
				ResetAt: now.Add(30 * time.Minute),
			}, nil
		}
	}

	v := Verdict{Allowed: true}
	c.vcMu.Lock()
	c.vc[userID] = cachedVerdict{verdict: v, expiresAt: now.Add(c.vcTTL)}
	c.vcMu.Unlock()
	return v, nil
}

func (c *Checker) readCounter(ctx context.Context, userID, metric, windowKey string) (float64, error) {
	row := c.pool.QueryRow(ctx, `
		SELECT COALESCE(value, 0)
		FROM gateway_quota_counters
		WHERE user_id = $1 AND metric = $2 AND window_key = $3
	`, userID, metric, windowKey)
	var v float64
	err := row.Scan(&v)
	if err != nil {
		if errors.Is(err, pgxNoRows()) {
			return 0, nil
		}
		return 0, err
	}
	return v, nil
}

func counterKey(metric, windowKey string) string {
	return metric + "|" + windowKey
}

// fetchCounters returns the current value for every (metric, windowKey) pair
// the caller asks about, in a single SQL query. Missing rows are simply
// omitted from the map (caller treats them as zero).
func (c *Checker) fetchCounters(ctx context.Context, userID string, metrics, windowKeys []string) (map[string]float64, error) {
	out := make(map[string]float64, len(metrics))
	if len(metrics) == 0 {
		return out, nil
	}
	rows, err := c.pool.Query(ctx, `
		SELECT metric, window_key, value
		FROM gateway_quota_counters
		WHERE user_id = $1
		  AND metric = ANY($2::text[])
		  AND window_key = ANY($3::text[])
	`, userID, metrics, windowKeys)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var m, w string
		var v float64
		if err := rows.Scan(&m, &w, &v); err != nil {
			continue
		}
		out[counterKey(m, w)] = v
	}
	return out, rows.Err()
}

type Increment struct {
	Metric string
	Delta  float64
}

func (c *Checker) IncrementAsync(ctx context.Context, userID string, increments []Increment) {
	if len(increments) == 0 {
		return
	}
	safego.Go("quota.IncrementAsync", func() {
		bg, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		now := time.Now().UTC()

		// Build all (window × metric) tuples and UPSERT them in ONE round-trip
		// via UNNEST. Previously this was up to ~25 sequential INSERTs.
		windowCount := len(Windows)
		incCount := 0
		for _, inc := range increments {
			if inc.Delta != 0 {
				incCount++
			}
		}
		if incCount == 0 {
			return
		}
		total := windowCount * incCount
		metrics := make([]string, 0, total)
		windowKeys := make([]string, 0, total)
		values := make([]float64, 0, total)
		resetAts := make([]time.Time, 0, total)
		for _, win := range Windows {
			resetAt := WindowResetAt(now, win.Key)
			for _, inc := range increments {
				if inc.Delta == 0 {
					continue
				}
				metrics = append(metrics, inc.Metric)
				windowKeys = append(windowKeys, BucketKey(inc.Metric, win.Key, now))
				values = append(values, inc.Delta)
				resetAts = append(resetAts, resetAt)
			}
		}
		_, err := c.pool.Exec(bg, `
			INSERT INTO gateway_quota_counters
				(user_id, metric, window_key, value, reset_at, updated_at)
			SELECT $1, m, w, v, r, NOW()
			FROM UNNEST(
				$2::text[],
				$3::text[],
				$4::float8[],
				$5::timestamptz[]
			) AS x(m, w, v, r)
			ON CONFLICT (user_id, metric, window_key) DO UPDATE
			SET value = gateway_quota_counters.value + EXCLUDED.value,
			    updated_at = NOW()
		`, userID, metrics, windowKeys, values, resetAts)
		if err != nil {
			log.Warn().Err(err).
				Str("user", userID).
				Int("rows", total).
				Msg("quota IncrementAsync batched UPSERT failed")
		}
	})
}
