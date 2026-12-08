package serviceauth

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/userauth"
)

const renewBefore = 90 * time.Second

type Source struct {
	key    string
	static string
	client *userauth.Client
	mu     sync.Mutex
	token  string
	exp    time.Time
}

func FromEnv(authURL string, staticVars ...string) *Source {
	s := &Source{key: strings.TrimSpace(os.Getenv("FLUXRT_SERVICE_KEY"))}
	for _, v := range staticVars {
		if t := strings.TrimSpace(os.Getenv(v)); t != "" {
			s.static = t
			break
		}
	}
	if base := firstNonEmpty(strings.TrimRight(authURL, "/"), strings.TrimRight(os.Getenv("FLUXRT_AUTH_URL"), "/")); s.key != "" && base != "" {
		s.client = userauth.NewClient(base)
	}
	return s
}

func NewStatic(token string) *Source { return &Source{static: token} }

func (s *Source) UsesKey() bool { return s != nil && s.key != "" }

func (s *Source) Token(ctx context.Context) string {
	if s == nil {
		return ""
	}
	if s.key == "" {
		return s.static
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token != "" && time.Until(s.exp) > renewBefore {
		return s.token
	}
	res, err := s.client.ExchangeAPIKey(ctx, s.key)
	if err != nil || res.AccessToken == "" {
		if s.token != "" && time.Now().Before(s.exp) {
			return s.token
		}
		return s.static
	}
	s.token = res.AccessToken
	s.exp = time.Now().Add(time.Duration(res.ExpiresIn) * time.Second)
	if res.ExpiresIn <= 0 {
		s.exp = time.Now().Add(55 * time.Minute)
	}
	return s.token
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
