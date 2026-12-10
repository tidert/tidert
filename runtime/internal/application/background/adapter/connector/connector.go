// Package connector is the fluxrt-background adapter that turns Connector Hub
// events into agent activations. It is the trigger-side twin of the tools path:
// it polls the Hub's generic /rpc/triggers/poll for an (user, app, trigger) and
// emits each normalized event into the standard activation pipeline (filter →
// route → reply → deliver), which wakes the agent through daemonclient.
//
// Two properties keep the daemon decharged and the whole thing generic to every
// connector: (1) ALL polling runs here in fluxrt-background — the daemon is
// only ever called (by the pipeline) when a real event fires; (2) the incremental
// CURSOR is owned by the Hub, so this adapter is stateless — it never persists
// anything, and adding a new trigger is a Hub schema entry, never code here.
package connector

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/adapter"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
)

// Provider is one armed connector trigger, bound to a user + app. Name is the
// per-user provider key (ChannelProviderName); UserID is the real id the Hub
// resolves the token and cursor under.
type Provider struct {
	AppID     string
	Name      string
	UserID    string
	Connector string
	Trigger   string
	Interval  time.Duration
}

type Adapter struct {
	mu        sync.Mutex
	providers []Provider
	// armed tracks each running loop's cancel func per provider name, so Disarm
	// actually stops the goroutine (same idiom as cron/rss).
	armed   map[string]context.CancelFunc
	hubBase string
	secret  string
	log     *slog.Logger
	client  *http.Client
	ctx     context.Context
	sink    adapter.Sink
}

func New(hubBase, secret string, providers []Provider, log *slog.Logger) *Adapter {
	return &Adapter{
		providers: providers,
		armed:     map[string]context.CancelFunc{},
		hubBase:   strings.TrimRight(hubBase, "/"),
		secret:    secret,
		log:       log,
		client:    &http.Client{Timeout: 30 * time.Second},
	}
}

func (a *Adapter) Name() string                                       { return "connector" }
func (a *Adapter) Send(context.Context, map[string]any, string) error { return nil }

func (a *Adapter) Start(ctx context.Context, sink adapter.Sink) error {
	a.mu.Lock()
	a.ctx = ctx
	a.sink = sink
	for _, p := range a.providers {
		if _, ok := a.armed[p.Name]; !ok {
			pctx, cancel := context.WithCancel(ctx)
			a.armed[p.Name] = cancel
			safego.Go("connector.loop", func() { a.loop(pctx, p, sink) })
		}
	}
	a.mu.Unlock()
	<-ctx.Done()
	return nil
}

func (a *Adapter) Arm(p Provider) {
	a.mu.Lock()
	replaced := false
	for i := range a.providers {
		if a.providers[i].Name == p.Name {
			a.providers[i] = p
			replaced = true
			break
		}
	}
	if !replaced {
		a.providers = append(a.providers, p)
	}
	baseCtx, sink := a.ctx, a.sink
	spawn := false
	var pctx context.Context
	if baseCtx != nil && sink != nil {
		if _, ok := a.armed[p.Name]; !ok {
			var cancel context.CancelFunc
			pctx, cancel = context.WithCancel(baseCtx)
			a.armed[p.Name] = cancel
			spawn = true
		}
	}
	a.mu.Unlock()
	if spawn {
		safego.Go("connector.loop", func() { a.loop(pctx, p, sink) })
	}
}

// Disarm stops the provider's polling goroutine (symmetric with Arm).
func (a *Adapter) Disarm(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	cancel, ok := a.armed[name]
	if !ok {
		return false
	}
	cancel()
	delete(a.armed, name)
	for i := range a.providers {
		if a.providers[i].Name == name {
			a.providers = append(a.providers[:i], a.providers[i+1:]...)
			break
		}
	}
	return true
}

func (a *Adapter) loop(ctx context.Context, p Provider, sink adapter.Sink) {
	interval := p.Interval
	if interval <= 0 {
		interval = 60 * time.Second
	}
	a.poll(ctx, p, sink)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.poll(ctx, p, sink)
		}
	}
}

type hubEvent struct {
	ID         string           `json:"id"`
	Connector  string           `json:"connector"`
	Trigger    string           `json:"trigger"`
	OccurredAt string           `json:"occurred_at"`
	Data       map[string]any   `json:"data"`
	DedupeKey  string           `json:"dedupe_key"`
	Files      []map[string]any `json:"files"`
}

type pollResponse struct {
	OK     bool       `json:"ok"`
	Events []hubEvent `json:"events"`
	Error  string     `json:"error"`
}

// poll asks the Hub for new events since its own persisted cursor and emits each
// into the activation pipeline. Stateless here: the Hub advances the cursor.
func (a *Adapter) poll(ctx context.Context, p Provider, sink adapter.Sink) {
	defer safego.Recover("connector.poll")
	body, _ := json.Marshal(map[string]string{
		"user_id": p.UserID,
		"app_id":  p.AppID,
		"name":    p.Trigger,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		a.hubBase+"/rpc/triggers/poll", bytes.NewReader(body))
	if err != nil {
		a.log.Warn("connector: poll request build failed", "provider", p.Name, "err", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Runtime-Service-Token", a.secret)

	resp, err := a.client.Do(req)
	if err != nil {
		a.log.Warn("connector: poll HTTP failed", "provider", p.Name, "err", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		a.log.Warn("connector: poll bad status", "provider", p.Name, "status", resp.StatusCode, "body", string(b))
		return
	}
	var pr pollResponse
	if err := json.NewDecoder(resp.Body).Decode(&pr); err != nil {
		a.log.Warn("connector: poll decode failed", "provider", p.Name, "err", err)
		return
	}
	if !pr.OK {
		// A gate/credential problem (e.g. disconnected) — surfaced by the Hub, not
		// fatal to the loop; the next tick retries once reconnected.
		if pr.Error != "" {
			a.log.Warn("connector: poll not ok", "provider", p.Name, "err", pr.Error)
		}
		return
	}

	for i, ev := range pr.Events {
		payload := make(map[string]any, len(ev.Data)+3)
		for k, v := range ev.Data {
			payload[k] = v
		}
		payload["connector"] = ev.Connector
		payload["trigger"] = ev.Trigger
		payload["occurred_at"] = ev.OccurredAt
		if len(ev.Files) > 0 {
			payload["files"] = ev.Files
		}
		if err := sink(ctx, adapter.Event{
			AppID:    p.AppID,
			Provider: p.Name,
			Adapter:  "connector",
			// Source = the canonical trigger name (e.g. "gmail.new_message"), so
			// the UI can render "Gmail · New message" from a run's source.
			DedupKey: dedupKey(p.Connector, p.Trigger, ev, i),
			Source:   p.Trigger,
			Message:  extractMessage(ev.Data),
			Payload:  payload,
		}); err != nil {
			a.log.Warn("connector: sink failed", "provider", p.Name, "err", err)
		}
	}
	if len(pr.Events) > 0 {
		a.log.Info("connector: trigger fired", "provider", p.Name,
			"connector", p.Connector, "trigger", p.Trigger, "events", len(pr.Events))
	}
}

func dedupKey(connector, trigger string, ev hubEvent, pos int) string {
	key := ev.DedupeKey
	if key == "" {
		key = ev.ID
	}
	if key == "" {
		return connector + ":" + trigger + ":pos" + itoa(pos)
	}
	return connector + ":" + trigger + ":" + key
}

// extractMessage builds a short human summary the pipeline can show/route on.
func extractMessage(data map[string]any) string {
	for _, k := range []string{"subject", "title", "name", "snippet", "text", "summary", "body"} {
		if v, ok := data[k].(string); ok && v != "" {
			if len(v) > 200 {
				v = v[:200] + "..."
			}
			return v
		}
	}
	return ""
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
