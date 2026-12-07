package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/apihttp"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/strutil"
)

type opsClient struct {
	base  string
	token string
	http  *http.Client
}

func (d *Daemon) opsClient() (*opsClient, error) {
	base := strings.TrimRight(d.cfg.Background.OpsURL, "/")
	if base == "" {
		return nil, errors.New("automations are not configured on this daemon")
	}
	return &opsClient{base: base, token: d.cfg.Background.OpsToken, http: &http.Client{Timeout: 15 * time.Second}}, nil
}

func (c *opsClient) do(ctx context.Context, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("background service unreachable: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("background service: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func rfc3339(t time.Time) string { return strutil.RFC3339(t) }

func (d *Daemon) webBase() string {
	if b := strings.TrimRight(d.cfg.Server.WebBaseURL, "/"); b != "" {
		return b
	}
	return d.publicAPIBase()
}

func firstNonEmpty(vals ...string) string { return strutil.FirstNonEmpty(vals...) }

type formLimiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}

var publicFormLimiter = &formLimiter{hits: map[string][]time.Time{}}

func (l *formLimiter) full(key string, max int, window time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, t := range l.hits[key] {
		if time.Since(t) < window {
			n++
		}
	}
	return n >= max
}

func (l *formLimiter) allow(key string, max int, window time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	kept := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if now.Sub(t) < window {
			kept = append(kept, t)
		}
	}
	if len(kept) >= max {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, now)
	if len(l.hits) > 20000 {
		for k, v := range l.hits {
			if len(v) == 0 || now.Sub(v[len(v)-1]) > 24*time.Hour {
				delete(l.hits, k)
			}
		}
	}
	return true
}

func clientIP(r *http.Request) string { return apihttp.ClientIP(r) }

func foldSearch(s string) string { return strutil.FoldSearch(s) }

func ruleLocation(tz string) *time.Location {
	if tz = strings.TrimSpace(tz); tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	return time.Local
}

func (d *Daemon) canRunInBackground(ctx context.Context, principal string) bool {
	if d.cfg == nil || !d.cfg.Auth.Enabled {
		return true
	}
	return d.wakeJWT(ctx, principal, "") != ""
}

func (d *Daemon) emitNotification(owner, kind, title, sessionID, appID string, params map[string]string) {
	if d.rt == nil || d.envelopeBuilder == nil || owner == "" {
		return
	}
	note := sessionstore.Event{
		Type:      sessionstore.EventNotification,
		SessionID: sessionID,
		AppID:     appID,
		UserID:    owner,
		Notification: &sessionstore.NotificationPayload{
			Kind:      kind,
			SessionID: sessionID,
			AppID:     appID,
			Title:     title,
			Params:    params,
		},
	}
	_ = d.rt.Emit(context.Background(), bridgeNamespace, "user:"+owner, "event", d.envelopeBuilder.Build(&note))
}

func (d *Daemon) toolSessionWorkdir(sessionID string) string {
	if d.sessionStore == nil || sessionID == "" {
		return ""
	}
	if root, _, isSub := sessionstore.SubAgentSession(sessionID); isSub {
		sessionID = root
	}
	st, err := d.sessionStore.State(sessionID)
	if err != nil {
		return ""
	}
	st.RLock()
	defer st.RUnlock()
	return st.Workdir
}

func (d *Daemon) dispatchAuthEvent(eventKey, toUserID string, variables map[string]any) {
	authURL := strings.TrimRight(os.Getenv("FLUXRT_AUTH_URL"), "/")
	secret := strings.TrimSpace(os.Getenv("FLUXRT_INTERNAL_EVENTS_SECRET"))
	if authURL == "" || secret == "" || strings.TrimSpace(toUserID) == "" {
		return
	}
	payload := map[string]any{
		"event_key":  eventKey,
		"to_user_id": toUserID,
		"source":     "daemon",
		"variables":  variables,
	}
	if loc := UserLocale(toUserID); loc != "" {
		payload["locale"] = loc
	}
	body, _ := json.Marshal(payload)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, authURL+"/internal/events/dispatch", bytes.NewReader(body))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Runtime-Service-Token", secret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			if d.logger != nil {
				d.logger.Warn("auth event dispatch failed", slog.String("event", eventKey), slog.String("err", err.Error()))
			}
			return
		}
		_ = resp.Body.Close()
	}()
}

func decodeStrings(raw string) map[string]string { return strutil.DecodeStrings(raw) }
