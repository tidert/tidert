package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

// API keys minted in the builder ("dk_...") are meant to be sent straight to
// the daemon like any other API key - no client-side exchange step. The auth
// service still only ever hands out short-lived access tokens for one
// (service_url + "/auth/keys/token"; see fluxrt-auth/api/keys.py), so the
// daemon does that exchange on the caller's behalf and caches the result
// until shortly before it expires. A cache hit costs a map lookup; only the
// first request for a given key - and one per refresh window after that -
// pays the network round trip.
const (
	apiKeyPrefix          = "dk_"
	apiKeyAccessMargin    = 30 * time.Second
	apiKeyExchangeMaxWait = 10 * time.Second
)

var errAPIKeyInvalid = errors.New("apikey: invalid or revoked")

var apiKeyExchangeCache sync.Map // sha256(key) hex -> apiKeyCacheEntry

var apiKeyHTTPClient = &http.Client{Timeout: apiKeyExchangeMaxWait}

type apiKeyExchangeResponse struct {
	AccessToken string   `json:"access_token"`
	ExpiresIn   int64    `json:"expires_in"`
	UserID      string   `json:"user_id"`
	Email       string   `json:"email"`
	DisplayName string   `json:"display_name"`
	Roles       []string `json:"roles"`
	Permissions []string `json:"permissions"`
}

// apiKeyIdentity is what a "dk_..." key resolves to: the caller's identity
// (for authorization, same as a JWT would give) plus the real short-lived
// JWT the exchange minted (for forwarding to the LLM gateway). The two must
// travel together and never be confused - forwarding the raw key itself to
// the gateway would fail, since the gateway only ever verifies JWTs.
type apiKeyIdentity struct {
	Claims       *VerifierClaims
	GatewayToken string
}

type apiKeyCacheEntry struct {
	identity *apiKeyIdentity
	exp      time.Time
}

// exchangeAPIKey trades a raw "dk_..." key for the identity it represents.
// The raw key never lives in the cache - only its hash does, mirroring how
// the auth service itself stores key_hash rather than the key.
func (d *Daemon) exchangeAPIKey(ctx context.Context, rawKey string) (*apiKeyIdentity, error) {
	if !strings.HasPrefix(rawKey, apiKeyPrefix) {
		return nil, errAPIKeyInvalid
	}
	sum := sha256.Sum256([]byte(rawKey))
	cacheKey := hex.EncodeToString(sum[:])

	if v, ok := apiKeyExchangeCache.Load(cacheKey); ok {
		entry := v.(apiKeyCacheEntry)
		if time.Now().Before(entry.exp) {
			return entry.identity, nil
		}
		apiKeyExchangeCache.Delete(cacheKey)
	}

	if d.authBaseURL() == "" {
		return nil, errAPIKeyInvalid
	}
	body, err := json.Marshal(map[string]string{"api_key": rawKey})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, apiKeyExchangeMaxWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.authBaseURL()+"/auth/keys/token", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := apiKeyHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errAPIKeyInvalid
	}

	var out apiKeyExchangeResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if out.UserID == "" {
		return nil, errAPIKeyInvalid
	}

	identity := &apiKeyIdentity{
		Claims: &VerifierClaims{
			UserID:      out.UserID,
			Email:       out.Email,
			Name:        out.DisplayName,
			Roles:       out.Roles,
			Permissions: out.Permissions,
			Raw:         tokenPayload(out.AccessToken),
		},
		GatewayToken: out.AccessToken,
	}

	ttl := time.Duration(out.ExpiresIn) * time.Second
	exp := time.Now().Add(ttl - apiKeyAccessMargin)
	if ttl <= apiKeyAccessMargin {
		exp = time.Now().Add(ttl)
	}
	apiKeyExchangeCache.Store(cacheKey, apiKeyCacheEntry{identity: identity, exp: exp})
	return identity, nil
}

func tokenPayload(jwt string) map[string]any {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}
