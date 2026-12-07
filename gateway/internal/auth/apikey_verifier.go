package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/rs/zerolog/log"
)

// APIKeyPrefix is the user-visible string every personal API key starts
// with. The middleware uses it to route the request to the API key
// verifier instead of the JWT verifier. Picked to match the convention
// every major LLM provider follows (sk-, sk-ant-, sk-or-, …) so users
// recognize what they're holding at a glance.
const APIKeyPrefix = "sk-fluxrt-"

const (
	apiKeyCacheTTL              = 60 * time.Second
	apiKeyCacheMax              = 1 << 16
	apiKeyMissTTL               = 30 * time.Second
	apiKeyDBTimeout             = 5 * time.Second
	apiKeyLastUsedFlushInterval = 5 * time.Second
	apiKeyLastUsedBatchMax      = 100
	apiKeyLastUsedChannelBuf    = 256
)

// APIKeyVerifier resolves "sk-fluxrt-*" tokens to a *Principal. The
// hot path is:
//  1. SHA-256 the token  (~100ns)
//  2. LRU cache lookup   (~5ns when hit)
//  3. DB query           (~200µs when miss, indexed)
//  4. async last_used_at update (batched, never blocks the caller)
//
// Result is the SAME *Principal type returned by the JWT verifier, so
// every downstream handler (quota, usage, billing, BYOK) is blind to
// the auth method.
type APIKeyVerifier struct {
	pool  APIKeyStore
	cache *lru.Cache[string, apiKeyCacheEntry]
	// unknown remembers, for a short while, hashes that matched no live key,
	// so a key tried again and again does not reach the database each time.
	unknown *lru.Cache[string, time.Time]

	// keyIDIndex maps key UUID → token hash so Invalidate(keyID) can
	// reach into the LRU without the original secret. Kept in sync at
	// every cache set/evict. sync.Map gives us atomic point operations
	// (Store/Delete) without serialising the verify hot path on a mutex.
	keyIDIndex sync.Map // map[string]string  (keyID → hash)

	// Pending last_used_at updates. Goroutine-safe drop-on-full (channel
	// buffer) — last_used_at is observability, not correctness.
	pendingUpdates chan string

	hits   atomic.Uint64
	misses atomic.Uint64

	bgCancel context.CancelFunc
	bgDone   chan struct{}
}

type apiKeyCacheEntry struct {
	principal *Principal
	keyID     string // for async last_used_at update
	expiresAt time.Time
}

// NewAPIKeyVerifier wires the verifier and starts the background
// last_used_at flusher. Call Close() at shutdown to drain pending
// updates.
type APIKeyStore interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func NewAPIKeyVerifier(ctx context.Context, pool APIKeyStore) (*APIKeyVerifier, error) {
	if pool == nil {
		return nil, errors.New("apikey: pool is required")
	}
	v := &APIKeyVerifier{}
	cache, err := lru.NewWithEvict[string, apiKeyCacheEntry](apiKeyCacheMax, func(h string, e apiKeyCacheEntry) {
		v.keyIDIndex.CompareAndDelete(e.keyID, h)
	})
	if err != nil {
		return nil, fmt.Errorf("apikey: lru init: %w", err)
	}
	unknown, err := lru.New[string, time.Time](apiKeyCacheMax)
	if err != nil {
		return nil, fmt.Errorf("apikey: lru init: %w", err)
	}
	bgCtx, cancel := context.WithCancel(ctx)
	*v = APIKeyVerifier{
		pool:           pool,
		cache:          cache,
		unknown:        unknown,
		pendingUpdates: make(chan string, apiKeyLastUsedChannelBuf),
		bgCancel:       cancel,
		bgDone:         make(chan struct{}),
	}
	go v.lastUsedFlushLoop(bgCtx)
	return v, nil
}

// Close drains the last_used_at queue and stops the background worker.
// Idempotent.
func (v *APIKeyVerifier) Close() {
	if v == nil {
		return
	}
	v.bgCancel()
	<-v.bgDone
}

// Stats returns cache hit/miss counters for /diagnostics or metrics
// scraping. Lock-free atomic load.
func (v *APIKeyVerifier) Stats() (hits, misses uint64) {
	return v.hits.Load(), v.misses.Load()
}

// Verify resolves an API key token to a *Principal. Returns a friendly
// error string the middleware can pass straight to the client.
//
// Hot path: 1 prefix check + 1 SHA-256 + 1 LRU lookup ≈ 150ns when cached.
// Cold path: + 1 indexed DB query ≈ 200µs.
//
// Errors are intentionally generic ("invalid_token: api_key_not_found")
// — never leak whether a key exists, is revoked, or is expired (timing
// attack hygiene).
func (v *APIKeyVerifier) Verify(token string) (*Principal, error) {
	if !strings.HasPrefix(token, APIKeyPrefix) {
		return nil, errors.New("invalid_token: not_an_api_key")
	}
	// Defensive: a half-initialised verifier (e.g. constructed in tests
	// without NewAPIKeyVerifier) must not panic — return a clean error.
	if v == nil || v.cache == nil || v.pool == nil {
		return nil, errors.New("invalid_token: api_keys_disabled")
	}

	h := apiKeyHash(token)

	if hit, ok := v.cache.Get(h); ok {
		if time.Now().Before(hit.expiresAt) {
			v.hits.Add(1)
			v.touchLastUsed(hit.keyID)
			return hit.principal, nil
		}
		v.cache.Remove(h)
	}
	if until, ok := v.unknown.Get(h); ok && time.Now().Before(until) {
		return nil, errors.New("invalid_token: api_key_not_found")
	}
	v.misses.Add(1)

	ctx, cancel := context.WithTimeout(context.Background(), apiKeyDBTimeout)
	defer cancel()

	var (
		keyID     string
		userID    string
		scopes    []string
		expiresAt *time.Time
	)
	err := v.pool.QueryRow(ctx, `
		SELECT id::text, user_id, scopes, expires_at
		FROM gateway_api_keys
		WHERE hash = $1
		  AND revoked_at IS NULL
		  AND (expires_at IS NULL OR expires_at > NOW())
	`, h).Scan(&keyID, &userID, &scopes, &expiresAt)
	if err != nil {
		// Don't disclose whether the key exists, was revoked, or expired.
		// Logged in debug for ops, returned generically to the client.
		if errors.Is(err, pgx.ErrNoRows) {
			v.unknown.Add(h, time.Now().Add(apiKeyMissTTL))
		}
		log.Debug().Err(err).Msg("api key lookup failed")
		return nil, errors.New("invalid_token: api_key_not_found")
	}

	p := &Principal{
		UserID:    userID,
		Roles:     scopes, // scopes ≈ what the user is allowed to do
		TokenType: "api_key",
		JTI:       keyID,
		RawClaims: map[string]any{
			"api_key_id":  keyID,
			"auth_method": "api_key",
			"scopes":      scopes,
		},
	}
	if expiresAt != nil {
		p.ExpiresAt = expiresAt.Unix()
	}

	ttl := apiKeyCacheTTL
	if p.ExpiresAt > 0 {
		until := time.Until(time.Unix(p.ExpiresAt, 0))
		if until < ttl {
			ttl = until
		}
	}
	if ttl > 0 {
		v.cache.Add(h, apiKeyCacheEntry{
			principal: p,
			keyID:     keyID,
			expiresAt: time.Now().Add(ttl),
		})
		// Keep reverse index in sync so Invalidate(keyID) can find the
		// hash without the original secret.
		v.keyIDIndex.Store(keyID, h)
	}

	v.touchLastUsed(keyID)
	return p, nil
}

// Invalidate removes any cached entry for the given key UUID. Called by
// the DELETE /v1/api-keys/{id} route the instant a key is revoked, so
// the next call with that key hits the DB → sees revoked_at IS NOT NULL
// → returns "not found" — no 60-second lag.
//
// Safe to call on a non-cached key (no-op). Safe to call concurrently
// with Verify (sync.Map handles the index point op; cache.Remove holds
// LRU's own mutex briefly).
func (v *APIKeyVerifier) Invalidate(keyID string) {
	if v == nil || keyID == "" {
		return
	}
	if h, ok := v.keyIDIndex.LoadAndDelete(keyID); ok {
		v.cache.Remove(h.(string))
	}
}

// touchLastUsed schedules an async last_used_at = NOW() update.
// Drops on channel-full — last_used_at is observability, never gates auth.
func (v *APIKeyVerifier) touchLastUsed(keyID string) {
	select {
	case v.pendingUpdates <- keyID:
	default:
		// Channel full; the user just won't see last_used_at updated
		// for this hit. Their previous hits already updated it.
	}
}

// lastUsedFlushLoop batches last_used_at updates. Flushes every
// apiKeyLastUsedFlushInterval, or earlier if the batch reaches
// apiKeyLastUsedBatchMax. On Close, drains the pending channel.
func (v *APIKeyVerifier) lastUsedFlushLoop(ctx context.Context) {
	defer close(v.bgDone)
	ticker := time.NewTicker(apiKeyLastUsedFlushInterval)
	defer ticker.Stop()

	batch := make(map[string]bool, apiKeyLastUsedBatchMax)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		ids := make([]string, 0, len(batch))
		for id := range batch {
			ids = append(ids, id)
		}
		clear(batch)

		flushCtx, cancel := context.WithTimeout(context.Background(), apiKeyDBTimeout)
		_, err := v.pool.Exec(flushCtx,
			`UPDATE gateway_api_keys SET last_used_at = NOW() WHERE id::text = ANY($1)`,
			ids,
		)
		cancel()
		if err != nil {
			log.Debug().Err(err).Int("batch", len(ids)).Msg("api key last_used_at flush failed")
		}
	}

	for {
		select {
		case <-ctx.Done():
			// Drain remaining pending IDs, then flush, then exit.
			for {
				select {
				case id := <-v.pendingUpdates:
					batch[id] = true
				default:
					flush()
					return
				}
			}
		case <-ticker.C:
			flush()
		case id := <-v.pendingUpdates:
			batch[id] = true
			if len(batch) >= apiKeyLastUsedBatchMax {
				flush()
			}
		}
	}
}

// apiKeyHash computes the SHA-256 of a token, hex-encoded (64 chars).
// Full hash (not truncated) — collision-resistant + matches the UNIQUE
// constraint on gateway_api_keys.hash.
func apiKeyHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// GenerateAPIKey creates a new random API key. Returns three values
// the create endpoint uses:
//
//	token  — the full secret (sk-fluxrt-XXXXX...). Show to user ONCE.
//	prefix — the first ~12 chars after sk-fluxrt-, for display only.
//	hash   — SHA-256(token) hex, what gets stored in gateway_api_keys.hash.
//
// The token entropy is 32 bytes (256 bits) — enough to be unguessable
// even with the entire universe trying.
func GenerateAPIKey() (token, prefix, hash string, err error) {
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return "", "", "", fmt.Errorf("apikey: rand: %w", err)
	}
	body := base64.RawURLEncoding.EncodeToString(b)
	token = APIKeyPrefix + body
	// Display prefix = full prefix + first 12 chars of body, so the
	// dashboard can show "sk-fluxrt-xK3pQ7vR2NfW..." to disambiguate
	// between keys.
	prefixBodyLen := 12
	if len(body) < prefixBodyLen {
		prefixBodyLen = len(body)
	}
	prefix = APIKeyPrefix + body[:prefixBodyLen]
	hash = apiKeyHash(token)
	return
}

// MaskAPIKey returns a redacted form ("sk-fluxrt-xK3p...****") safe
// to put in logs. Used by the audit plugin and error responses.
func MaskAPIKey(token string) string {
	if !strings.HasPrefix(token, APIKeyPrefix) {
		return "****"
	}
	body := token[len(APIKeyPrefix):]
	keep := 6
	if len(body) < keep {
		return APIKeyPrefix + strings.Repeat("*", len(body))
	}
	return APIKeyPrefix + body[:keep] + "****"
}
