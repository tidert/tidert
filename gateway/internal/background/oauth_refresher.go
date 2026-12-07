package background

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/fluxrt/fluxrt/gateway/internal/credentials"
	"github.com/fluxrt/fluxrt/gateway/internal/db"
	"github.com/fluxrt/fluxrt/gateway/internal/safego"
)

// osGetenv lets us shadow os.Getenv in tests if ever needed; in
// production it's a straight pass-through.
var osGetenv = os.Getenv

const (
	oauthRefreshInterval = 60 * time.Second
	oauthSafetyWindow    = 10 * time.Minute

	// defaultClaudeCodeClientID is Anthropic's hard-coded Claude Code
	// OAuth client_id. Anthropic has rotated it in the past; override
	// via FLUXRT_GATEWAY_CLAUDE_CODE_CLIENT_ID env var if a future
	// rotation breaks refresh without a binary rebuild.
	defaultClaudeCodeClientID = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
)

func claudeCodeClientID() string {
	if v := osGetenv("FLUXRT_GATEWAY_CLAUDE_CODE_CLIENT_ID"); v != "" {
		return v
	}
	return defaultClaudeCodeClientID
}

func RunOAuthRefresher(ctx context.Context, pool *db.Pool, cipher *credentials.Cipher, repo *credentials.Repo) {
	if pool == nil || cipher == nil {
		return
	}
	safego.GoForever(ctx, "oauth_refresher", func() {
		ticker := time.NewTicker(oauthRefreshInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := sweepOAuthCredentials(ctx, pool, cipher, repo); err != nil {
					log.Warn().Err(err).Msg("oauth_refresher sweep failed")
				}
			}
		}
	})
}

// RefreshCredentialNow runs ONE refresh for the given credential,
// regardless of expiry. Used by the operator-facing
// `POST /admin/oauth/refresh/{cred_id}` button when an admin wants to
// force a fresh token (typical case: provider revoked + reissued keys
// out-of-band; user can't wait for the next 60 s sweep tick).
//
// Returns an error describing why the refresh failed; nil on success.
// Always re-reads the credential from the DB so the caller's view of
// the row stays consistent with the encrypted blob we just wrote.
func RefreshCredentialNow(ctx context.Context, pool *db.Pool, cipher *credentials.Cipher, repo *credentials.Repo, credID uuid.UUID) error {
	var provider string
	var encrypted []byte
	if err := pool.QueryRow(ctx, `
		SELECT provider_slug, encrypted_value
		FROM gateway_credentials WHERE id=$1 AND status='active'
	`, credID).Scan(&provider, &encrypted); err != nil {
		return fmt.Errorf("credential_not_found_or_inactive: %w", err)
	}
	plaintext, err := cipher.Decrypt(encrypted)
	if err != nil {
		return fmt.Errorf("decrypt_failed: %w", err)
	}
	var secret map[string]string
	if err := json.Unmarshal([]byte(plaintext), &secret); err != nil {
		return fmt.Errorf("malformed_secret_payload: %w", err)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	var updated map[string]string
	switch provider {
	case "claude_code":
		updated = refreshClaudeCode(ctx, client, secret)
	case "github_copilot":
		updated = refreshGitHubCopilot(ctx, client, secret)
	default:
		updated = refreshOAuth2(ctx, client, secret)
	}
	if updated == nil {
		return fmt.Errorf("upstream_refresh_returned_nil (see oauth_refresher logs for provider=%s)", provider)
	}
	newPlain, _ := json.Marshal(updated)
	newEncrypted, err := cipher.Encrypt(string(newPlain))
	if err != nil {
		return fmt.Errorf("encrypt_failed: %w", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE gateway_credentials SET encrypted_value=$1, cipher_version=1 WHERE id=$2
	`, newEncrypted, credID); err != nil {
		return fmt.Errorf("db_write_failed: %w", err)
	}
	if repo != nil {
		repo.Invalidate("cred:" + credID.String())
	}
	log.Info().Str("provider", provider).Str("cred_id", credID.String()).Msg("oauth_refresher: forced refresh via admin endpoint")
	return nil
}

func sweepOAuthCredentials(ctx context.Context, pool *db.Pool, cipher *credentials.Cipher, repo *credentials.Repo) error {
	rows, err := pool.Query(ctx, `
		SELECT id, provider_slug, encrypted_value
		FROM gateway_credentials
		WHERE status='active' AND provider_slug IN ('claude_code', 'github_copilot', 'google', 'notion', 'slack', 'discord')
	`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type cred struct {
		ID        uuid.UUID
		Provider  string
		Encrypted []byte
	}
	var creds []cred
	for rows.Next() {
		var c cred
		if err := rows.Scan(&c.ID, &c.Provider, &c.Encrypted); err == nil {
			creds = append(creds, c)
		}
	}
	client := &http.Client{Timeout: 10 * time.Second}
	for _, c := range creds {
		plaintext, err := cipher.Decrypt(c.Encrypted)
		if err != nil {
			continue
		}
		var secret map[string]string
		if err := json.Unmarshal([]byte(plaintext), &secret); err != nil {
			continue
		}
		var updated map[string]string
		switch c.Provider {
		case "claude_code":
			if !needsRefresh(secret["expires_at"], true) {
				continue
			}
			updated = refreshClaudeCode(ctx, client, secret)
		case "github_copilot":
			if !needsRefresh(secret["api_key_expires_at"], false) {
				continue
			}
			updated = refreshGitHubCopilot(ctx, client, secret)
		default:
			if !needsRefresh(secret["expires_at"], false) {
				continue
			}
			updated = refreshOAuth2(ctx, client, secret)
		}
		if updated == nil {
			continue
		}
		newPlain, _ := json.Marshal(updated)
		encrypted, err := cipher.Encrypt(string(newPlain))
		if err != nil {
			continue
		}
		if _, err := pool.Exec(ctx, `UPDATE gateway_credentials SET encrypted_value=$1, cipher_version=1 WHERE id=$2`, encrypted, c.ID); err == nil {
			if repo != nil {
				repo.Invalidate("cred:" + c.ID.String())
			}
			log.Info().Str("provider", c.Provider).Str("cred_id", c.ID.String()).Msg("oauth_refresher renewed credential")
		}
	}
	return nil
}

func needsRefresh(expiresStr string, millis bool) bool {
	if expiresStr == "" {
		return false
	}
	expires, err := strconv.ParseInt(expiresStr, 10, 64)
	if err != nil {
		return false
	}
	if millis {
		expires = expires / 1000
	}
	now := time.Now().Unix()
	return expires-now < int64(oauthSafetyWindow.Seconds())
}

func refreshClaudeCode(ctx context.Context, client *http.Client, secret map[string]string) map[string]string {
	refresh := secret["refresh_token"]
	if refresh == "" {
		log.Warn().Msg("oauth_refresher: claude_code refresh skipped — no refresh_token in credential")
		return nil
	}
	body, _ := json.Marshal(map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": refresh,
		"client_id":     claudeCodeClientID(),
	})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://console.anthropic.com/v1/oauth/token", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		// Transport error (DNS, TCP, TLS, timeout). Silent failure
		// is exactly how we ended up not noticing claude-code
		// credentials going stale for hours; log explicitly with
		// enough context to debug from Loki / journalctl.
		log.Warn().Err(err).Msg("oauth_refresher: claude_code refresh transport error")
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		// Read the body to surface the upstream error message.
		errBody, _ := io.ReadAll(resp.Body)
		log.Warn().
			Int("status", resp.StatusCode).
			Str("body", truncate(string(errBody), 256)).
			Msg("oauth_refresher: claude_code refresh upstream rejection")
		// 400 = malformed request (our bug), 401 = revoked /
		// invalid refresh token (user must re-authenticate), 403 =
		// rate-limited or client banned. None of these recover by
		// retrying with the same payload, so the next sweep will
		// log the same error again — that's the signal to act on.
		return nil
	}
	raw, _ := io.ReadAll(resp.Body)
	var data map[string]any
	_ = json.Unmarshal(raw, &data)
	expiresIn := intOf(data["expires_in"], 0)
	return map[string]string{
		"access_token":  strOf(data["access_token"], ""),
		"refresh_token": strOf(data["refresh_token"], refresh),
		"expires_at":    fmt.Sprintf("%d", time.Now().UnixMilli()+int64(expiresIn)*1000),
	}
}

// truncate trims a string to n bytes, appending "…" when cut. Used to
// keep upstream error bodies log-line-sized without losing the head
// of the message.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func refreshGitHubCopilot(ctx context.Context, client *http.Client, secret map[string]string) map[string]string {
	oauth := secret["oauth_token"]
	if oauth == "" {
		log.Warn().Msg("oauth_refresher: copilot refresh skipped — no oauth_token in credential")
		return nil
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/copilot_internal/v2/token", nil)
	req.Header.Set("Authorization", "token "+oauth)
	req.Header.Set("Editor-Version", "vscode/1.96.0")
	req.Header.Set("Editor-Plugin-Version", "copilot-chat/0.27.0")
	req.Header.Set("User-Agent", "GithubCopilot/1.270.0")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		log.Warn().Err(err).Msg("oauth_refresher: copilot refresh transport error")
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		errBody, _ := io.ReadAll(resp.Body)
		log.Warn().
			Int("status", resp.StatusCode).
			Str("body", truncate(string(errBody), 256)).
			Msg("oauth_refresher: copilot refresh upstream rejection")
		return nil
	}
	raw, _ := io.ReadAll(resp.Body)
	var data map[string]any
	_ = json.Unmarshal(raw, &data)
	return map[string]string{
		"oauth_token":        oauth,
		"api_key":            strOf(data["token"], ""),
		"api_key_expires_at": fmt.Sprintf("%d", intOf(data["expires_at"], 0)),
	}
}

func refreshOAuth2(ctx context.Context, client *http.Client, secret map[string]string) map[string]string {
	refresh := secret["refresh_token"]
	endpoint := secret["token_endpoint"]
	clientID := secret["client_id"]
	if refresh == "" || endpoint == "" || clientID == "" {
		log.Warn().
			Bool("has_refresh", refresh != "").
			Bool("has_endpoint", endpoint != "").
			Bool("has_client_id", clientID != "").
			Msg("oauth_refresher: oauth2 refresh skipped — credential missing required fields")
		return nil
	}
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refresh)
	form.Set("client_id", clientID)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		log.Warn().Str("endpoint", endpoint).Err(err).Msg("oauth_refresher: oauth2 refresh transport error")
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		errBody, _ := io.ReadAll(resp.Body)
		log.Warn().
			Str("endpoint", endpoint).
			Int("status", resp.StatusCode).
			Str("body", truncate(string(errBody), 256)).
			Msg("oauth_refresher: oauth2 refresh upstream rejection")
		return nil
	}
	raw, _ := io.ReadAll(resp.Body)
	var data map[string]any
	_ = json.Unmarshal(raw, &data)
	out := make(map[string]string, len(secret))
	for k, v := range secret {
		out[k] = v
	}
	if at := strOf(data["access_token"], ""); at != "" {
		out["access_token"] = at
	}
	if rt := strOf(data["refresh_token"], ""); rt != "" {
		out["refresh_token"] = rt
	}
	if expiresIn := intOf(data["expires_in"], 0); expiresIn > 0 {
		out["expires_at"] = fmt.Sprintf("%d", time.Now().Unix()+int64(expiresIn))
	}
	return out
}

func strOf(v any, def string) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return def
}

func intOf(v any, def int) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return def
}
