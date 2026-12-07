package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	revocationPullEvery = 30 * time.Second
	revocationPage      = 5000
)

type revocationItem struct {
	JTI       string `json:"jti"`
	ExpiresAt int64  `json:"expires_at"`
	RevokedAt int64  `json:"revoked_at"`
}

type revocationFeed struct {
	mu          sync.RWMutex
	jtis        map[string]int64
	since       int64
	cutoffs     map[string]int64
	cutoffSince int64
}

const issuedAtSkew = 6

var revokedTokens = &revocationFeed{jtis: map[string]int64{}, cutoffs: map[string]int64{}}

func (f *revocationFeed) cutBefore(userID string, issuedAt int64) bool {
	if userID == "" || issuedAt <= 0 {
		return false
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	nb, ok := f.cutoffs[userID]
	return ok && issuedAt+issuedAtSkew < nb
}

type sessionCutoff struct {
	UserID    string `json:"user_id"`
	NotBefore int64  `json:"not_before"`
}

func (f *revocationFeed) pullCutoffs(ctx context.Context, client *http.Client, url, secret string) error {
	f.mu.RLock()
	since := f.cutoffSince
	f.mu.RUnlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s?since=%d", url, since), nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Runtime-Service-Token", secret)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("session cutoffs answered %d", resp.StatusCode)
	}
	var items []sessionCutoff
	if err := json.NewDecoder(resp.Body).Decode(&items); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cutoffs == nil {
		f.cutoffs = map[string]int64{}
	}
	for _, c := range items {
		if c.UserID != "" && c.NotBefore > f.cutoffs[c.UserID] {
			f.cutoffs[c.UserID] = c.NotBefore
		}
		if c.NotBefore > f.cutoffSince {
			f.cutoffSince = c.NotBefore - 1
		}
	}
	return nil
}

func (f *revocationFeed) revoked(jti string) bool {
	if jti == "" {
		return false
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	_, ok := f.jtis[jti]
	return ok
}

func (f *revocationFeed) add(items []revocationItem, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, it := range items {
		if it.JTI == "" {
			continue
		}
		f.jtis[it.JTI] = it.ExpiresAt
		if it.RevokedAt > f.since {
			f.since = it.RevokedAt
		}
	}
	for jti, exp := range f.jtis {
		if exp > 0 && exp < now.Add(-time.Hour).Unix() {
			delete(f.jtis, jti)
		}
	}
}

func (f *revocationFeed) pull(ctx context.Context, client *http.Client, url string) error {
	for page := 0; page < 20; page++ {
		f.mu.RLock()
		since := f.since
		f.mu.RUnlock()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s?since=%d&limit=%d", url, since, revocationPage), nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		var items []revocationItem
		err = json.NewDecoder(resp.Body).Decode(&items)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("revocation feed answered %d", resp.StatusCode)
		}
		if err != nil {
			return err
		}
		f.add(items, time.Now().UTC())
		if len(items) < revocationPage {
			return nil
		}
	}
	return nil
}

func revocationFeedURL(jwksURL string) string {
	trimmed := strings.TrimRight(jwksURL, "/")
	if base := strings.TrimSuffix(trimmed, "/.well-known/jwks.json"); base != trimmed {
		return base + "/auth/revocations"
	}
	return ""
}

func startRevocationFeed(ctx context.Context, url string) {
	if url == "" {
		return
	}
	cutoffsURL := strings.TrimSuffix(url, "/auth/revocations") + "/internal/sessions/cutoffs"
	secret := strings.TrimSpace(os.Getenv("FLUXRT_INTERNAL_EVENTS_SECRET"))
	client := &http.Client{Timeout: 15 * time.Second}
	go func() {
		t := time.NewTicker(revocationPullEvery)
		defer t.Stop()
		for {
			pctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			if err := revokedTokens.pull(pctx, client, url); err != nil {
				log.Warn().Err(err).Msg("auth: revocation feed not read, keeping the last list")
			}
			if secret != "" {
				if err := revokedTokens.pullCutoffs(pctx, client, cutoffsURL, secret); err != nil {
					log.Warn().Err(err).Msg("auth: session cutoffs not read, keeping the last ones")
				}
			}
			cancel()
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}
