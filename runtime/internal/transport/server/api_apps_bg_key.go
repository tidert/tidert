package server

import (
	"bytes"
	"encoding/json"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

const bgAuthAPIKeyName = "api_key"

// backgroundAuthURL is the account service that issues keys for unattended
// work, "" when none is configured: a user's token is never sent anywhere else.
func (d *Daemon) backgroundAuthURL() string {
	if u := strings.TrimSpace(d.cfg.Background.AuthURL); u != "" {
		return strings.TrimRight(u, "/")
	}
	return strings.TrimRight(strings.TrimSpace(d.cfg.Auth.ServiceURL), "/")
}

var (
	bgKeyPending sync.Map
	bgKeyTried   sync.Map
)

// bgKeyRetryAfter spaces the tries for an owner whose key could not be made: never a call on every request.
const bgKeyRetryAfter = 5 * time.Minute

// keepAnsweringWhenAway gives every signed-in owner the key that lets their agents work while they are away
// (answer customers at night, pick up an opening after a restart), on their first request, once.
func (d *Daemon) keepAnsweringWhenAway(next http.Handler) http.Handler {
	if d.backgroundAuthURL() == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uid, tok := userIDOf(r.Context()), bearerToken(r)
		if uid != "" && uid != "anonymous" && !strings.HasPrefix(uid, embedUserPrefix) && tok != "" && !strings.HasPrefix(tok, apiKeyPrefix) && !d.hasBackgroundKey(uid) {
			if at, ok := bgKeyTried.Load(uid); ok && time.Since(at.(time.Time)) < bgKeyRetryAfter {
				next.ServeHTTP(w, r)
				return
			}
			if _, busy := bgKeyPending.LoadOrStore(uid, true); !busy {
				bgKeyTried.Store(uid, time.Now())
				go func() {
					defer safego.Recover("server.keepAnsweringWhenAway")
					defer bgKeyPending.Delete(uid)
					d.ensureBackgroundAPIKey(uid, tok)
				}()
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (d *Daemon) hasBackgroundKey(userID string) bool {
	existing, ok := d.ensureSecretStore().get(userID, bgAuthApp, bgAuthAPIKeyName)
	return ok && existing != ""
}

func (d *Daemon) ensureBackgroundAPIKey(userID, accessToken string) string {
	if userID == "" || accessToken == "" || d.backgroundAuthURL() == "" {
		return ""
	}
	if existing, ok := d.ensureSecretStore().get(userID, bgAuthApp, bgAuthAPIKeyName); ok && existing != "" {
		return ""
	}

	// quiet: minted by FluxRT, not by the owner, so no "new API key" email.
	body, err := json.Marshal(map[string]any{"name": "fluxrt-background", "quiet": true})
	if err != nil {
		return ""
	}
	req, err := http.NewRequest(http.MethodPost, d.backgroundAuthURL()+"/auth/keys", bytes.NewReader(body))
	if err != nil {
		return ""
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return ""
	}
	var out struct {
		Secret string `json:"secret"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.Secret == "" {
		return ""
	}
	d.ensureSecretStore().set(userID, bgAuthApp, bgAuthAPIKeyName, out.Secret)
	if d.logger != nil {
		d.logger.Info("background key created", slog.String("user", userID))
	}
	return out.Secret
}
