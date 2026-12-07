package mcpoauth

import (
	"context"
	"sync"
	"time"
)

// Refresher exchanges a refresh token for a fresh token, using whatever the
// provider's token endpoint requires (auth style, body encoding). Each provider
// registers its own so GetToken can renew an expiring token transparently,
// without mcpoauth having to model every endpoint's quirks. Return (nil, err)
// when the refresh token is rejected — the token is then treated as unusable.
type Refresher func(ctx context.Context, refreshToken string) (*Token, error)

// refreshBuffer refreshes a token this many seconds before it actually expires,
// so a consumer never receives one that dies mid-request.
const refreshBuffer = 300

// RegisterRefresher wires how to refresh tokens for a provider (e.g.
// "github"). Called once at startup, per provider.
func (s *Service) RegisterRefresher(provider string, fn Refresher) {
	if provider == "" || fn == nil {
		return
	}
	s.refreshMu.Lock()
	if s.refreshers == nil {
		s.refreshers = map[string]Refresher{}
	}
	s.refreshers[provider] = fn
	s.refreshMu.Unlock()
}

func (s *Service) refresherFor(provider string) Refresher {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	return s.refreshers[provider]
}

// refreshLock serialises refreshes per (user, provider) so two concurrent reads
// of an expired token don't both spend a single-use refresh token.
func (s *Service) refreshLock(userID, provider string) func() {
	key := userID + "\x00" + provider
	s.refreshLkMu.Lock()
	if s.refreshLks == nil {
		s.refreshLks = map[string]*sync.Mutex{}
	}
	mu := s.refreshLks[key]
	if mu == nil {
		mu = &sync.Mutex{}
		s.refreshLks[key] = mu
	}
	s.refreshLkMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// tokenExpiringSoon reports whether tok is within refreshBuffer of expiry. A
// token with no ExpiresAt (non-expiring, e.g. a classic GitHub OAuth token)
// never triggers a refresh.
func tokenExpiringSoon(tok *Token) bool {
	return tok != nil && tok.ExpiresAt != 0 && time.Now().UTC().Unix() >= tok.ExpiresAt-refreshBuffer
}
