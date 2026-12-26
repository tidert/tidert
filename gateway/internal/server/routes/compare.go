package routes

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tidert/tidert/gateway/internal/db"
	"github.com/tidert/tidert/gateway/internal/models"
)

const maxCompareCandidates = 20

type compareScope struct {
	UserID string
	AppID  string
}

type compareBucket struct {
	input                                    int
	requests                                 int64
	fresh, completion, cacheRead, cacheWrite int64
	audioSeconds                             float64
	billed                                   float64
}

type compareVolume struct {
	Requests        int64   `json:"requests"`
	CacheHits       int64   `json:"cache_hits"`
	Transcriptions  int64   `json:"transcriptions"`
	PromptTokens    int64   `json:"prompt_tokens"`
	CompletionTok   int64   `json:"completion_tokens"`
	NonCachedInput  int64   `json:"non_cached_input_tokens"`
	CacheReadTok    int64   `json:"cache_read_tokens"`
	CacheWriteTok   int64   `json:"cache_write_tokens"`
	AudioSeconds    float64 `json:"audio_seconds"`
	AudioMinutes    float64 `json:"audio_minutes"`
	LargeRequests   int64   `json:"requests_above_a_price_tier"`
	BilledCostUSD   float64 `json:"billed_cost_usd"`
	FirstCallAt     *string `json:"first_call_at"`
	LastCallAt      *string `json:"last_call_at"`
	DistinctUsers   int64   `json:"users"`
	DistinctApps    int64   `json:"apps"`
	ErroredRequests int64   `json:"errors"`
}

type compareObserved struct {
	Requests     int64    `json:"requests"`
	AvgLatencyMS *float64 `json:"avg_latency_ms"`
	ErrorRate    *float64 `json:"error_rate"`
}

type compareProvider struct {
	Model           string   `json:"model"`
	Provider        string   `json:"provider"`
	Requests        int64    `json:"requests"`
	Share           float64  `json:"share"`
	Errors          int64    `json:"errors"`
	ErrorRate       float64  `json:"error_rate"`
	HandedOff       int64    `json:"handed_off"`
	P50MS           *float64 `json:"p50_latency_ms"`
	P95MS           *float64 `json:"p95_latency_ms"`
	FirstTokenCalls int64    `json:"first_token_calls"`
	FirstTokenP50MS *float64 `json:"first_token_p50_ms"`
	FirstTokenP95MS *float64 `json:"first_token_p95_ms"`
	OutputTokPerSec *float64 `json:"output_tokens_per_second"`
}

type compareRow struct {
	Alias        string           `json:"alias"`
	Provider     *string          `json:"provider"`
	RealModel    *string          `json:"real_model_id"`
	Found        bool             `json:"found"`
	Priced       bool             `json:"priced"`
	Source       bool             `json:"is_source"`
	CostUSD      *float64         `json:"cost_usd"`
	ChatCostUSD  *float64         `json:"chat_cost_usd"`
	AudioCostUSD *float64         `json:"audio_cost_usd"`
	DeltaUSD     *float64         `json:"delta_usd"`
	DeltaPct     *float64         `json:"delta_pct"`
	PerRequest   *float64         `json:"cost_per_request_usd"`
	Multiplier   float64          `json:"token_multiplier"`
	Tiered       bool             `json:"has_price_tiers"`
	Observed     *compareObserved `json:"observed"`
}

type compareResult struct {
	Source        string            `json:"source"`
	Days          int               `json:"days"`
	From          string            `json:"from"`
	Until         string            `json:"until"`
	UserID        *string           `json:"user_id"`
	AppID         *string           `json:"app_id"`
	Volume        compareVolume     `json:"volume"`
	ActualCostUSD float64           `json:"actual_cost_usd"`
	SourceListUSD *float64          `json:"source_list_cost_usd"`
	Candidates    []compareRow      `json:"candidates"`
	Providers     []compareProvider `json:"providers"`
}

func compareAliases(ctx context.Context, pool *db.Pool, repo *models.Repo, scope compareScope, source string, candidates []string, win window) (compareResult, error) {
	catalog := map[string]models.Model{}
	if repo != nil {
		list, err := repo.List(ctx)
		if err != nil {
			return compareResult{}, err
		}
		for _, m := range list {
			catalog[m.Alias] = m
		}
	}
	tiers := map[int]bool{}
	for _, a := range append([]string{source}, candidates...) {
		if m, ok := catalog[a]; ok {
			for _, t := range m.TierInputs() {
				tiers[t] = true
			}
		}
	}
	thresholds := make([]int, 0, len(tiers))
	for t := range tiers {
		thresholds = append(thresholds, t)
	}
	sort.Ints(thresholds)

	where := []string{"model = $1", "created_at >= $2", "created_at < $3"}
	args := []any{source, win.From, win.Until()}
	if scope.UserID != "" {
		args = append(args, scope.UserID)
		where = append(where, "user_id = $"+strconv.Itoa(len(args)))
	}
	if scope.AppID != "" {
		args = append(args, scope.AppID)
		where = append(where, "app_id = $"+strconv.Itoa(len(args)))
	}
	bucket := "0"
	if len(thresholds) > 0 {
		parts := make([]string, 0, len(thresholds))
		for _, t := range thresholds {
			args = append(args, t)
			parts = append(parts, "CASE WHEN input_tokens > $"+strconv.Itoa(len(args))+" THEN 1 ELSE 0 END")
		}
		bucket = strings.Join(parts, " + ")
	}
	filter := strings.Join(where, " AND ")
	rows, err := pool.Query(ctx, `
		SELECT `+bucket+` AS bucket,
		       COUNT(*),
		       COALESCE(SUM(CASE WHEN p - cr - cw > 0 THEN p - cr - cw ELSE 0 END), 0),
		       COALESCE(SUM(c), 0), COALESCE(SUM(cr), 0), COALESCE(SUM(cw), 0),
		       COALESCE(SUM(audio), 0)::float8,
		       COALESCE(SUM(billed), 0)::float8
		FROM (
			SELECT COALESCE(prompt_tokens, 0) AS p, COALESCE(completion_tokens, 0) AS c,
			       COALESCE(cache_read_tokens, 0) AS cr, COALESCE(cache_write_tokens, 0) AS cw,
			       COALESCE(audio_seconds, 0) AS audio, COALESCE(total_cost_usd, 0) AS billed,
			       CASE WHEN COALESCE(prompt_tokens, 0) >= COALESCE(cache_read_tokens, 0) + COALESCE(cache_write_tokens, 0)
			            THEN COALESCE(prompt_tokens, 0)
			            ELSE COALESCE(cache_read_tokens, 0) + COALESCE(cache_write_tokens, 0) END AS input_tokens
			FROM gateway_usage_events
			WHERE `+filter+` AND NOT COALESCE(cache_hit, FALSE)
		) calls
		GROUP BY 1
	`, args...)
	if err != nil {
		return compareResult{}, err
	}
	var buckets []compareBucket
	vol := compareVolume{}
	for rows.Next() {
		var k int
		var b compareBucket
		if err := rows.Scan(&k, &b.requests, &b.fresh, &b.completion, &b.cacheRead, &b.cacheWrite, &b.audioSeconds, &b.billed); err != nil {
			rows.Close()
			return compareResult{}, err
		}
		if k > 0 && k <= len(thresholds) {
			b.input = thresholds[k-1] + 1
			vol.LargeRequests += b.requests
		}
		buckets = append(buckets, b)
		vol.Requests += b.requests
		vol.NonCachedInput += b.fresh
		vol.CompletionTok += b.completion
		vol.CacheReadTok += b.cacheRead
		vol.CacheWriteTok += b.cacheWrite
		vol.AudioSeconds += b.audioSeconds
		vol.BilledCostUSD += b.billed
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return compareResult{}, err
	}

	var first, last *time.Time
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE cache_hit),
		       COUNT(*) FILTER (WHERE kind = 'transcription'),
		       COALESCE(SUM(prompt_tokens), 0),
		       COUNT(*) FILTER (WHERE error_class IS NOT NULL AND error_class <> 'cache_hit'),
		       COUNT(DISTINCT user_id), COUNT(DISTINCT app_id),
		       MIN(created_at), MAX(created_at)
		FROM gateway_usage_events WHERE `+filter, args[:len(args)-len(thresholds)]...).Scan(
		&vol.CacheHits, &vol.Transcriptions, &vol.PromptTokens, &vol.ErroredRequests, &vol.DistinctUsers, &vol.DistinctApps, &first, &last); err != nil {
		return compareResult{}, err
	}
	if first != nil {
		s := first.UTC().Format(time.RFC3339)
		vol.FirstCallAt = &s
	}
	if last != nil {
		s := last.UTC().Format(time.RFC3339)
		vol.LastCallAt = &s
	}
	vol.Requests += vol.CacheHits
	vol.AudioMinutes = round4(vol.AudioSeconds / 60)
	vol.AudioSeconds = round2(vol.AudioSeconds)
	vol.BilledCostUSD = round6(vol.BilledCostUSD)

	price := func(m models.Model) (chat, audio float64) {
		for _, b := range buckets {
			chat += m.PriceTotals(b.fresh, b.completion, b.cacheRead, b.cacheWrite, 0, 0, 0, b.input)
			audio += m.PriceTotals(0, 0, 0, 0, b.audioSeconds, 0, 0, b.input)
		}
		return chat, audio
	}
	var sourceList *float64
	if m, ok := catalog[source]; ok && priced(m) {
		c, a := price(m)
		v := round6(c + a)
		sourceList = &v
	}

	observed, err := compareObservedStats(ctx, pool, scope, candidates, source, win)
	if err != nil {
		return compareResult{}, err
	}
	providers, err := compareProviderStats(ctx, pool, scope, candidates, source, win)
	if err != nil {
		return compareResult{}, err
	}

	seen := map[string]bool{}
	list := append([]string{source}, candidates...)
	out := make([]compareRow, 0, len(list))
	for i, alias := range list {
		if seen[alias] {
			continue
		}
		seen[alias] = true
		row := compareRow{Alias: alias, Source: i == 0, Multiplier: 1}
		if o, ok := observed[alias]; ok {
			row.Observed = o
		}
		m, ok := catalog[alias]
		if !ok {
			out = append(out, row)
			continue
		}
		row.Found = true
		prov, real := m.ProviderSlug, m.RealModelID
		row.Provider, row.RealModel = &prov, &real
		if m.TokenMultiplier > 0 {
			row.Multiplier = m.TokenMultiplier
		}
		row.Tiered = len(m.TierInputs()) > 0
		row.Priced = priced(m)
		if !row.Priced {
			out = append(out, row)
			continue
		}
		c, a := price(m)
		total, chat, audio := round6(c+a), round6(c), round6(a)
		row.CostUSD, row.ChatCostUSD, row.AudioCostUSD = &total, &chat, &audio
		if served := vol.Requests - vol.CacheHits; served > 0 {
			v := round6((c + a) / float64(served))
			row.PerRequest = &v
		}
		if sourceList != nil {
			d := round6(c + a - *sourceList)
			row.DeltaUSD = &d
			if *sourceList > 0 {
				pct := round2((c + a - *sourceList) / *sourceList * 100)
				row.DeltaPct = &pct
			}
		}
		out = append(out, row)
	}

	res := compareResult{
		Source:        source,
		Days:          win.Days(),
		From:          win.From.UTC().Format(time.RFC3339),
		Until:         win.To.UTC().Format(time.RFC3339),
		Volume:        vol,
		ActualCostUSD: vol.BilledCostUSD,
		SourceListUSD: sourceList,
		Candidates:    out,
		Providers:     providers,
	}
	if scope.UserID != "" {
		res.UserID = &scope.UserID
	}
	if scope.AppID != "" {
		res.AppID = &scope.AppID
	}
	return res, nil
}

func priced(m models.Model) bool {
	if m.CostPer1KInput > 0 || m.CostPer1KOutput > 0 || m.CostPer1KCacheRead > 0 || m.CostPer1KCacheWrite > 0 || m.CostPerMinuteAudio > 0 {
		return true
	}
	for _, t := range m.PriceTiers {
		if t.CostPer1KInput > 0 || t.CostPer1KOutput > 0 {
			return true
		}
	}
	return false
}

func compareFilter(scope compareScope, aliases []string, win window) (string, []any) {
	args := []any{win.From, win.Until()}
	ph := make([]string, 0, len(aliases))
	for _, a := range aliases {
		args = append(args, a)
		ph = append(ph, "$"+strconv.Itoa(len(args)))
	}
	where := "created_at >= $1 AND created_at < $2 AND model IN (" + strings.Join(ph, ", ") + ") AND NOT COALESCE(cache_hit, FALSE)"
	if scope.UserID != "" {
		args = append(args, scope.UserID)
		where += " AND user_id = $" + strconv.Itoa(len(args))
	}
	if scope.AppID != "" {
		args = append(args, scope.AppID)
		where += " AND app_id = $" + strconv.Itoa(len(args))
	}
	return where, args
}

const compareFailed = "(error_class IS NOT NULL AND error_class <> 'cache_hit')"

func compareProviderStats(ctx context.Context, pool *db.Pool, scope compareScope, candidates []string, source string, win window) ([]compareProvider, error) {
	where, args := compareFilter(scope, append([]string{source}, candidates...), win)
	okLatency := "CASE WHEN " + compareFailed + " THEN NULL ELSE " + exactLatencyMS + " END"
	firstToken := "CASE WHEN " + compareFailed + " THEN NULL ELSE " + exactFirstTokenMS + " END"
	streamed := "NOT " + compareFailed + " AND first_token_ns IS NOT NULL AND latency_ns > first_token_ns AND completion_tokens > 0"
	rows, err := pool.Query(ctx, `
		SELECT model, COALESCE(NULLIF(served_by, ''), NULLIF(provider, ''), 'unknown'),
		       COUNT(*),
		       COUNT(*) FILTER (WHERE `+compareFailed+`),
		       percentile_cont(0.5) WITHIN GROUP (ORDER BY `+okLatency+`),
		       percentile_cont(0.95) WITHIN GROUP (ORDER BY `+okLatency+`),
		       COUNT(*) FILTER (WHERE first_token_ns IS NOT NULL AND NOT `+compareFailed+`),
		       percentile_cont(0.5) WITHIN GROUP (ORDER BY `+firstToken+`),
		       percentile_cont(0.95) WITHIN GROUP (ORDER BY `+firstToken+`),
		       COALESCE(SUM(CASE WHEN `+streamed+` THEN completion_tokens ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN `+streamed+` THEN CAST(latency_ns - first_token_ns AS DOUBLE PRECISION) ELSE 0 END), 0)::float8
		FROM gateway_usage_events
		WHERE `+where+`
		GROUP BY 1, 2
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []compareProvider{}
	totals := map[string]int64{}
	for rows.Next() {
		var p compareProvider
		var p50, p95, f50, f95 *float64
		var outTok int64
		var genNS float64
		if err := rows.Scan(&p.Model, &p.Provider, &p.Requests, &p.Errors, &p50, &p95, &p.FirstTokenCalls, &f50, &f95, &outTok, &genNS); err != nil {
			return nil, err
		}
		p.P50MS, p.P95MS, p.FirstTokenP50MS, p.FirstTokenP95MS = round2p(p50), round2p(p95), round2p(f50), round2p(f95)
		if outTok > 0 && genNS > 0 {
			v := round2(float64(outTok) / (genNS / 1e9))
			p.OutputTokPerSec = &v
		}
		if p.Requests > 0 {
			p.ErrorRate = round4(float64(p.Errors) / float64(p.Requests))
		}
		totals[p.Model] += p.Requests
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	hand, err := pool.Query(ctx, `
		SELECT model, provider, COUNT(*)
		FROM gateway_usage_events
		WHERE `+where+` AND provider <> '' AND served_by <> '' AND served_by <> provider
		GROUP BY 1, 2
	`, args...)
	if err != nil {
		return nil, err
	}
	defer hand.Close()
	handed := map[[2]string]int64{}
	for hand.Next() {
		var m, p string
		var n int64
		if err := hand.Scan(&m, &p, &n); err != nil {
			return nil, err
		}
		handed[[2]string{m, p}] = n
	}
	if err := hand.Err(); err != nil {
		return nil, err
	}
	seen := map[[2]string]bool{}
	for i := range out {
		k := [2]string{out[i].Model, out[i].Provider}
		seen[k] = true
		out[i].HandedOff = handed[k]
		if t := totals[out[i].Model]; t > 0 {
			out[i].Share = round4(float64(out[i].Requests) / float64(t))
		}
	}
	for k, n := range handed {
		if !seen[k] {
			out = append(out, compareProvider{Model: k[0], Provider: k[1], HandedOff: n})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Model != out[j].Model {
			return out[i].Model < out[j].Model
		}
		if out[i].Requests != out[j].Requests {
			return out[i].Requests > out[j].Requests
		}
		return out[i].Provider < out[j].Provider
	})
	return out, nil
}

func round2p(v *float64) *float64 {
	if v == nil {
		return nil
	}
	r := round2(*v)
	return &r
}

func compareObservedStats(ctx context.Context, pool *db.Pool, scope compareScope, candidates []string, source string, win window) (map[string]*compareObserved, error) {
	aliases := append([]string{source}, candidates...)
	args := []any{win.From, win.Until()}
	ph := make([]string, 0, len(aliases))
	for _, a := range aliases {
		args = append(args, a)
		ph = append(ph, "$"+strconv.Itoa(len(args)))
	}
	where := "created_at >= $1 AND created_at < $2 AND model IN (" + strings.Join(ph, ", ") + ")"
	if scope.UserID != "" {
		args = append(args, scope.UserID)
		where += " AND user_id = $" + strconv.Itoa(len(args))
	}
	if scope.AppID != "" {
		args = append(args, scope.AppID)
		where += " AND app_id = $" + strconv.Itoa(len(args))
	}
	rows, err := pool.Query(ctx, `
		SELECT model, COUNT(*),
		       AVG(COALESCE(CAST(latency_ns AS DOUBLE PRECISION) / 1000000, latency_ms))::float8,
		       COUNT(*) FILTER (WHERE error_class IS NOT NULL AND error_class <> 'cache_hit')
		FROM gateway_usage_events
		WHERE `+where+` AND NOT COALESCE(cache_hit, FALSE)
		GROUP BY model
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*compareObserved{}
	for rows.Next() {
		var model string
		var n, errs int64
		var lat *float64
		if err := rows.Scan(&model, &n, &lat, &errs); err != nil {
			return nil, err
		}
		o := &compareObserved{Requests: n}
		if lat != nil {
			v := round2(*lat)
			o.AvgLatencyMS = &v
		}
		if n > 0 {
			v := round4(float64(errs) / float64(n))
			o.ErrorRate = &v
		}
		out[model] = o
	}
	return out, rows.Err()
}

func compareParams(w http.ResponseWriter, r *http.Request) (string, []string, bool) {
	q := r.URL.Query()
	source := strings.TrimSpace(q.Get("source"))
	var candidates []string
	for _, c := range splitCSV(q.Get("candidates")) {
		if c = strings.TrimSpace(c); c != "" && c != source {
			candidates = append(candidates, c)
		}
	}
	if source == "" || len(candidates) == 0 {
		writeJSON(w, http.StatusBadRequest, errPayload("bad_request", "source and at least one candidate other than the source are required"))
		return "", nil, false
	}
	if len(candidates) > maxCompareCandidates {
		writeJSON(w, http.StatusBadRequest, errPayload("bad_request", "at most "+strconv.Itoa(maxCompareCandidates)+" candidates"))
		return "", nil, false
	}
	return source, candidates, true
}
