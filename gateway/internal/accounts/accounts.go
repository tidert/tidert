package accounts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/tidert/tidert/gateway/internal/auth"
	"github.com/tidert/tidert/gateway/internal/db"
)

const (
	SessionPrefix     = auth.AccountSessionPrefix
	SessionTTL        = 12 * time.Hour
	MinPasswordLength = 12
	MaxPasswordLength = 256
	maxFailures       = 5
	failureWindow     = 15 * time.Minute
	maxTrackedKeys    = 10000
)

var (
	ErrAccountExists    = errors.New("an account already exists: sign in with it")
	ErrInvalidUsername  = errors.New("the username takes 3 to 64 characters: letters, digits and . _ @ -")
	ErrWeakPassword     = errors.New("the password needs at least 12 characters")
	ErrLongPassword     = errors.New("the password takes at most 256 characters")
	ErrBadCredentials   = errors.New("this username and password do not match")
	ErrTooManyAttempts  = errors.New("too many failed attempts: wait 15 minutes")
	usernamePattern     = regexp.MustCompile(`^[a-z0-9._@-]{3,64}$`)
	dummyHash, dummyErr = hashPassword("tide-dummy-password-for-timing")
)

type Store struct {
	pool *db.Pool
	now  func() time.Time

	mu       sync.Mutex
	failures map[string][]time.Time
}

func New(pool *db.Pool) *Store {
	return &Store{pool: pool, now: time.Now, failures: map[string][]time.Time{}}
}

func NormalizeUsername(u string) string { return strings.ToLower(strings.TrimSpace(u)) }

func validate(username, password string) error {
	if !usernamePattern.MatchString(username) {
		return ErrInvalidUsername
	}
	n := utf8.RuneCountInString(password)
	if n < MinPasswordLength {
		return ErrWeakPassword
	}
	if len(password) > MaxPasswordLength {
		return ErrLongPassword
	}
	return nil
}

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Store) HasAccount(ctx context.Context) (bool, error) {
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM gateway_dashboard_accounts`).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *Store) CreateFirst(ctx context.Context, username, password string) (string, error) {
	username = NormalizeUsername(username)
	if err := validate(username, password); err != nil {
		return "", err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return "", err
	}
	id, err := randomToken(12)
	if err != nil {
		return "", err
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO gateway_dashboard_accounts (id, username, password_hash, setup_slot, created_at_ns)
		SELECT $1, $2, $3, 1, $4
		WHERE NOT EXISTS (SELECT 1 FROM gateway_dashboard_accounts)
	`, "acct_"+id, username, hash, s.now().UnixNano())
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "unique") {
		return "", ErrAccountExists
	}
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "", ErrAccountExists
	}
	return "acct_" + id, nil
}

func (s *Store) blocked(key string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	recent := s.failures[key][:0]
	for _, at := range s.failures[key] {
		if now.Sub(at) < failureWindow {
			recent = append(recent, at)
		}
	}
	if len(recent) == 0 {
		delete(s.failures, key)
		return false
	}
	s.failures[key] = recent
	return len(recent) >= maxFailures
}

func (s *Store) fail(keys []string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.failures) >= maxTrackedKeys {
		for k, at := range s.failures {
			if len(at) == 0 || now.Sub(at[len(at)-1]) >= failureWindow {
				delete(s.failures, k)
			}
		}
	}
	for _, k := range keys {
		if len(s.failures) < maxTrackedKeys || s.failures[k] != nil {
			s.failures[k] = append(s.failures[k], now)
		}
	}
}

func (s *Store) Login(ctx context.Context, username, password, ip string) (string, time.Time, error) {
	username = NormalizeUsername(username)
	now := s.now()
	keys := []string{"u:" + username, "ip:" + ip}
	if s.blocked(keys[0], now) || s.blocked(keys[1], now) {
		return "", time.Time{}, ErrTooManyAttempts
	}
	if len(password) > MaxPasswordLength {
		s.fail(keys, now)
		return "", time.Time{}, ErrBadCredentials
	}
	var id, hash string
	err := s.pool.QueryRow(ctx, `SELECT id, password_hash FROM gateway_dashboard_accounts WHERE username = $1`, username).Scan(&id, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		if dummyErr == nil {
			_, _ = checkPassword(dummyHash, password)
		}
		s.fail(keys, now)
		return "", time.Time{}, ErrBadCredentials
	}
	if err != nil {
		return "", time.Time{}, err
	}
	ok, err := checkPassword(hash, password)
	if err != nil {
		return "", time.Time{}, err
	}
	if !ok {
		s.fail(keys, now)
		return "", time.Time{}, ErrBadCredentials
	}
	secret, err := randomToken(32)
	if err != nil {
		return "", time.Time{}, err
	}
	token := SessionPrefix + secret
	exp := now.Add(SessionTTL)
	if _, err := s.pool.Exec(ctx, `DELETE FROM gateway_dashboard_sessions WHERE expires_at_ns <= $1`, now.UnixNano()); err != nil {
		return "", time.Time{}, err
	}
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO gateway_dashboard_sessions (token_hash, account_id, created_at_ns, expires_at_ns)
		VALUES ($1, $2, $3, $4)
	`, tokenHash(token), id, now.UnixNano(), exp.UnixNano()); err != nil {
		return "", time.Time{}, err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE gateway_dashboard_accounts SET last_login_ns = $1 WHERE id = $2`, now.UnixNano(), id); err != nil {
		return "", time.Time{}, err
	}
	return token, exp, nil
}

func (s *Store) Session(token string) (string, time.Time, bool) {
	if !strings.HasPrefix(token, SessionPrefix) {
		return "", time.Time{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var username string
	var expNS int64
	err := s.pool.QueryRow(ctx, `
		SELECT a.username, s.expires_at_ns
		FROM gateway_dashboard_sessions s JOIN gateway_dashboard_accounts a ON a.id = s.account_id
		WHERE s.token_hash = $1
	`, tokenHash(token)).Scan(&username, &expNS)
	if err != nil {
		return "", time.Time{}, false
	}
	exp := time.Unix(0, expNS)
	if !s.now().Before(exp) {
		return "", time.Time{}, false
	}
	return username, exp, true
}

func (s *Store) Logout(ctx context.Context, token string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM gateway_dashboard_sessions WHERE token_hash = $1`, tokenHash(token))
	return err
}

type Setup struct {
	Finished bool
	Skipped  bool
}

func (s *Store) SetupState(ctx context.Context) (Setup, error) {
	var skipped int
	err := s.pool.QueryRow(ctx, `SELECT skipped FROM gateway_setup WHERE id = 1`).Scan(&skipped)
	if errors.Is(err, pgx.ErrNoRows) {
		return Setup{}, nil
	}
	if err != nil {
		return Setup{}, err
	}
	return Setup{Finished: true, Skipped: skipped != 0}, nil
}

func (s *Store) FinishSetup(ctx context.Context, skipped bool, by string) error {
	flag := 0
	if skipped {
		flag = 1
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO gateway_setup (id, finished_at_ns, skipped, finished_by) VALUES (1, $1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET finished_at_ns = EXCLUDED.finished_at_ns, skipped = EXCLUDED.skipped, finished_by = EXCLUDED.finished_by
	`, s.now().UnixNano(), flag, by)
	return err
}

func (s *Store) ReopenSetup(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM gateway_setup WHERE id = 1`)
	return err
}
