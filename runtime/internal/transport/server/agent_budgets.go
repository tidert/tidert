package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
	"github.com/tidert/tidert/runtime/internal/platform/safego"
	"gorm.io/gorm/clause"
)

const (
	budgetFarInterval     = 15 * time.Minute
	budgetNearInterval    = 5 * time.Minute
	budgetHotInterval     = time.Minute
	budgetConfirmInterval = 30 * time.Second
	budgetReleaseInterval = 30 * time.Minute
	budgetErrorBackoff    = 2 * time.Minute
	budgetSessionLimit    = 5000
)

type budgetKey struct {
	Principal string
	Channel   string
	Handle    string
}

type budgetLedger struct {
	policy   schema.MemberBudget
	base     float64
	rate     float64
	pending  int64
	synced   bool
	syncing  bool
	dirty    bool
	lastSync time.Time
	state    int
}

func (l *budgetLedger) projected() float64 {
	return l.base + float64(l.pending)*l.rate
}

type budgetEngine struct {
	d        *Daemon
	sessions sync.Map
	mu       sync.Mutex
	ledgers  map[budgetKey]*budgetLedger
	wake     chan struct{}
	started  sync.Once
	errLogAt sync.Map
}

var (
	budgetEnginesMu sync.Mutex
	budgetEngines   = map[*Daemon]*budgetEngine{}
)

func (d *Daemon) budgets() *budgetEngine {
	budgetEnginesMu.Lock()
	defer budgetEnginesMu.Unlock()
	e := budgetEngines[d]
	if e == nil {
		e = &budgetEngine{d: d, ledgers: map[budgetKey]*budgetLedger{}, wake: make(chan struct{}, 1)}
		budgetEngines[d] = e
	}
	return e
}

func (e *budgetEngine) start(ctx context.Context) {
	e.started.Do(func() {
		d := e.d
		if d.sessionStore != nil {
			if _, err := d.sessionStore.SubscribeAll(func(ev sessionstore.Event) {
				if ev.Type == sessionstore.EventTokenUsage && ev.Cost != nil {
					e.onUsage(ev.SessionID, ev.Cost.TokensIn+ev.Cost.TokensOut)
				}
			}); err != nil && d.logger != nil {
				d.logger.Warn("budgets: token usage subscription failed", "err", err.Error())
			}
		}
		go func() {
			defer safego.Recover("server.start")
			e.loadTracked(ctx)
			e.loop(ctx)
		}()
	})
}

func (e *budgetEngine) nudge() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *budgetEngine) policyOf(key budgetKey) (schema.MemberBudget, bool) {
	if e.d.appMgr == nil || key.Channel == "" {
		return schema.MemberBudget{}, false
	}
	def, err := e.d.appMgr.GetManifest(context.Background(), key.Channel)
	if err != nil || def == nil || def.Channel == nil {
		return schema.MemberBudget{}, false
	}
	m := channelMemberDef(def, key.Handle)
	if m == nil || m.Budget == nil || m.Budget.USD <= 0 {
		return schema.MemberBudget{}, false
	}
	return m.Budget.Normalized(), true
}

func (e *budgetEngine) ledger(key budgetKey) *budgetLedger {
	policy, ok := e.policyOf(key)
	e.mu.Lock()
	defer e.mu.Unlock()
	l := e.ledgers[key]
	if !ok {
		delete(e.ledgers, key)
		return nil
	}
	if l == nil {
		l = &budgetLedger{policy: policy, dirty: true}
		e.ledgers[key] = l
		e.nudge()
		return l
	}
	if l.policy.Days != policy.Days {
		l.synced = false
		e.nudge()
	}
	l.policy = policy
	return l
}

func (e *budgetEngine) track(ctx context.Context, sid string, key budgetKey) {
	if sid == "" || key.Channel == "" || key.Handle == "" {
		return
	}
	if prev, ok := e.sessions.Load(sid); ok && prev.(budgetKey) == key {
		return
	}
	e.sessions.Store(sid, key)
	e.ledger(key)
	if e.d.gdb != nil {
		_ = e.d.gdb.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&models.BudgetSession{
			SessionID: sid, Principal: key.Principal, ChannelApp: key.Channel, Handle: key.Handle, CreatedAt: time.Now().UTC(),
		}).Error
	}
}

func (e *budgetEngine) onUsage(sid string, tokens int64) {
	v, ok := e.sessions.Load(sid)
	if !ok || tokens <= 0 {
		return
	}
	e.mu.Lock()
	l := e.ledgers[v.(budgetKey)]
	if l != nil {
		l.pending += tokens
		l.dirty = true
	}
	e.mu.Unlock()
	if l != nil {
		e.nudge()
	}
}

func (e *budgetEngine) blocks(key budgetKey, activity string) bool {
	l := e.ledger(key)
	if l == nil {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !l.policy.Covers(activity) || !l.synced {
		return false
	}
	if l.projected() < l.policy.USD {
		return false
	}
	e.nudge()
	return l.policy.OnLimit == schema.BudgetPauseNew
}

func (e *budgetEngine) spend(key budgetKey) (float64, schema.MemberBudget, bool) {
	l := e.ledger(key)
	if l == nil {
		return 0, schema.MemberBudget{}, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return l.projected(), l.policy, l.synced
}

func budgetInterval(l *budgetLedger) time.Duration {
	ratio := l.projected() / l.policy.USD
	switch {
	case ratio >= 1:
		return budgetConfirmInterval
	case ratio*100 >= float64(l.policy.AlertPercent):
		return budgetHotInterval
	case ratio >= 0.5:
		return budgetNearInterval
	default:
		return budgetFarInterval
	}
}

func (e *budgetEngine) due(now time.Time) map[[2]string][]budgetKey {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := map[[2]string][]budgetKey{}
	for key, l := range e.ledgers {
		if l.syncing {
			continue
		}
		since := now.Sub(l.lastSync)
		ready := !l.synced && since >= budgetConfirmInterval ||
			l.dirty && since >= budgetInterval(l) ||
			!l.dirty && l.state == 2 && since >= budgetReleaseInterval
		if !ready {
			continue
		}
		l.syncing = true
		group := [2]string{key.Principal, strconv.Itoa(l.policy.Days)}
		out[group] = append(out[group], key)
	}
	return out
}

func (e *budgetEngine) loop(ctx context.Context) {
	tick := time.NewTicker(budgetConfirmInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-e.wake:
		}
		e.syncDue(ctx, time.Now())
	}
}

func (e *budgetEngine) syncDue(ctx context.Context, now time.Time) {
	for group, keys := range e.due(now) {
		days, _ := strconv.Atoi(group[1])
		e.syncGroup(ctx, group[0], days, keys)
	}
}

type gatewaySessionCost struct {
	SessionID        string  `json:"session_id"`
	CostUSD          float64 `json:"cost_usd"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
}

func (e *budgetEngine) syncGroup(ctx context.Context, principal string, days int, keys []budgetKey) {
	e.mu.Lock()
	snapshot := map[budgetKey]int64{}
	for _, k := range keys {
		if l := e.ledgers[k]; l != nil {
			snapshot[k] = l.pending
		}
	}
	e.mu.Unlock()

	sessions, err := e.d.gatewaySessionCosts(ctx, principal, days)
	now := time.Now()

	cost := map[budgetKey]float64{}
	tokens := map[budgetKey]int64{}
	for _, s := range sessions {
		v, ok := e.sessions.Load(s.SessionID)
		if !ok {
			continue
		}
		k := v.(budgetKey)
		cost[k] += s.CostUSD
		tokens[k] += s.PromptTokens + s.CompletionTokens
	}

	type notice struct {
		key   budgetKey
		kind  string
		spent float64
		pol   schema.MemberBudget
	}
	var notices []notice
	e.mu.Lock()
	for _, k := range keys {
		l := e.ledgers[k]
		if l == nil {
			continue
		}
		l.syncing = false
		l.lastSync = now
		if err != nil {
			l.lastSync = now.Add(budgetErrorBackoff - budgetConfirmInterval)
			continue
		}
		l.base = cost[k]
		if tokens[k] > 0 {
			l.rate = cost[k] / float64(tokens[k])
		}
		l.pending -= snapshot[k]
		if l.pending < 0 {
			l.pending = 0
		}
		l.dirty = l.pending > 0
		l.synced = true
		state := 0
		if l.base >= l.policy.USD {
			state = 2
		} else if l.base*100 >= l.policy.USD*float64(l.policy.AlertPercent) {
			state = 1
		}
		if state > l.state {
			kind := "budget_alert"
			if state == 2 {
				kind = "budget_reached"
			}
			notices = append(notices, notice{k, kind, l.base, l.policy})
		}
		l.state = state
	}
	e.mu.Unlock()

	if err != nil {
		e.logError(principal, err)
		return
	}
	for _, n := range notices {
		e.notify(ctx, n.key, n.kind, n.spent, n.pol)
	}
}

func (e *budgetEngine) logError(principal string, err error) {
	if e.d.logger == nil {
		return
	}
	if last, ok := e.errLogAt.Load(principal); ok && time.Since(last.(time.Time)) < 30*time.Minute {
		return
	}
	e.errLogAt.Store(principal, time.Now())
	e.d.logger.Warn("budgets: gateway spend unavailable, keeping last known figures", "user", principal, "err", err.Error())
}

func (e *budgetEngine) memberName(ctx context.Context, key budgetKey) string {
	if e.d.appMgr != nil {
		if def, err := e.d.appMgr.GetManifest(ctx, key.Channel); err == nil && def != nil {
			if m := channelMemberDef(def, key.Handle); m != nil && m.Identity != "" {
				if who, err := e.d.identityOrNil(ctx, key.Principal, m.Identity); err == nil && who != nil {
					return who.Name
				}
			}
		}
	}
	return "@" + key.Handle
}

func (e *budgetEngine) notify(ctx context.Context, key budgetKey, kind string, spent float64, p schema.MemberBudget) {
	name := e.memberName(ctx, key)
	params := map[string]string{
		"agent":   name,
		"handle":  key.Handle,
		"channel": key.Channel,
		"spent":   strconv.FormatFloat(spent, 'f', 2, 64),
		"budget":  strconv.FormatFloat(p.USD, 'f', 2, 64),
		"days":    strconv.Itoa(p.Days),
		"action":  p.OnLimit,
	}
	title := fmt.Sprintf("%s: %s $ / %s $ (%d d)", name, params["spent"], params["budget"], p.Days)
	e.d.emitNotification(key.Principal, kind, title, e.d.channelSessionOf(ctx, key.Principal, key.Channel), key.Channel, params)
	if e.d.logger != nil {
		e.d.logger.Info("agent "+kind, "user", key.Principal, "channel", key.Channel, "member", key.Handle, "spent", spent, "budget", p.USD, "days", p.Days, "on_limit", p.OnLimit)
	}
}

func (d *Daemon) channelSessionOf(ctx context.Context, principal, channelApp string) string {
	if d.gdb == nil {
		return ""
	}
	return d.channelMainForPrincipal(ctx, principal, channelApp)
}

func (e *budgetEngine) loadTracked(ctx context.Context) {
	d := e.d
	if d.gdb == nil {
		return
	}
	since := time.Now().Add(-time.Duration(schema.BudgetMaxDays) * 24 * time.Hour)
	var rows []models.BudgetSession
	if d.gdb.WithContext(ctx).Where("created_at >= ?", since).Find(&rows).Error != nil {
		return
	}
	for _, r := range rows {
		key := budgetKey{Principal: r.Principal, Channel: r.ChannelApp, Handle: r.Handle}
		e.sessions.Store(r.SessionID, key)
		e.ledger(key)
	}
	var members []models.ChannelMemberSession
	if d.gdb.WithContext(ctx).Where("created_at >= ?", since).Find(&members).Error == nil {
		for _, m := range members {
			if _, ok := e.sessions.Load(m.MemberSession); ok {
				continue
			}
			if owner, app, err := d.sessionOwnerApp(m.ChannelSession); err == nil && owner == m.Principal {
				e.track(ctx, m.MemberSession, budgetKey{Principal: m.Principal, Channel: app, Handle: m.Handle})
			}
		}
	}
	for _, source := range budgetSources {
		for _, t := range source(d, ctx, since) {
			if _, ok := e.sessions.Load(t.session); !ok {
				e.track(ctx, t.session, t.key)
			}
		}
	}
}

type trackedSession struct {
	session string
	key     budgetKey
}

var budgetSources []func(d *Daemon, ctx context.Context, since time.Time) []trackedSession

func registerBudgetSource(source func(d *Daemon, ctx context.Context, since time.Time) []trackedSession) {
	budgetSources = append(budgetSources, source)
}

func (e *budgetEngine) memberKey(ctx context.Context, principal, ch, identityHandle, appID string) (budgetKey, bool) {
	if ch == "" || principal == "" || e.d.appMgr == nil {
		return budgetKey{}, false
	}
	def, err := e.d.appMgr.GetManifest(ctx, ch)
	if err != nil || def == nil || def.Channel == nil {
		return budgetKey{}, false
	}
	identityHandle = strings.TrimPrefix(identityHandle, "@")
	var byApp string
	for _, m := range def.Channel.Members {
		if identityHandle != "" && m.Identity == identityHandle {
			return budgetKey{Principal: principal, Channel: ch, Handle: m.Handle}, true
		}
		if byApp == "" && m.AppID == appID && (identityHandle == "" || m.Identity == "") {
			byApp = m.Handle
		}
	}
	if byApp == "" {
		return budgetKey{}, false
	}
	return budgetKey{Principal: principal, Channel: ch, Handle: byApp}, true
}

func (d *Daemon) gatewaySessionCosts(ctx context.Context, userID string, days int) ([]gatewaySessionCost, error) {
	base := ""
	if d.cfg != nil {
		base = strings.TrimRight(d.cfg.Workers.LLM.GatewayURL, "/")
	}
	if base == "" {
		return nil, errors.New("no gateway configured")
	}
	token, err := d.accessTokenForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, errors.New("no background token for this user")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	url := fmt.Sprintf("%s/v1/usage/me/sessions?days=%d&limit=%d", base, days, budgetSessionLimit)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("gateway usage: HTTP %d", resp.StatusCode)
	}
	var body struct {
		Sessions []gatewaySessionCost `json:"sessions"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	return body.Sessions, nil
}

// GET /api/team/channels/{app_id}/budgets
func (d *Daemon) getChannelBudgets(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	channel := chi.URLParam(r, "app_id")
	out := []map[string]any{}
	if d.appMgr != nil {
		if def, err := d.appMgr.GetManifest(r.Context(), channel); err == nil && def != nil && def.Channel != nil {
			e := d.budgets()
			for _, m := range def.Channel.Members {
				spent, policy, known := e.spend(budgetKey{Principal: userID, Channel: channel, Handle: m.Handle})
				if policy.USD <= 0 {
					continue
				}
				row := map[string]any{"handle": m.Handle, "budget_usd": policy.USD, "days": policy.Days, "alert_percent": policy.AlertPercent, "on_limit": policy.OnLimit}
				if known {
					row["spent_usd"] = spent
				}
				out = append(out, row)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": out})
}
