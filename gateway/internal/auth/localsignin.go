package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	LocalSessionPrefix = "tide-local-"
	LocalCodeTTL       = 2 * time.Minute
	LocalSessionTTL    = 8 * time.Hour
	maxLocalCodes      = 16
	maxLocalSessions   = 64
	localSecretBytes   = 32
)

var ErrTooManyLocalCodes = errors.New("auth: too many sign-in codes are waiting; use one or wait two minutes")

type LocalSignIn struct {
	mu       sync.Mutex
	now      func() time.Time
	codes    []localEntry
	sessions map[[sha256.Size]byte]time.Time
}

type localEntry struct {
	hash    [sha256.Size]byte
	expires time.Time
}

func NewLocalSignIn() *LocalSignIn {
	return &LocalSignIn{now: time.Now, sessions: map[[sha256.Size]byte]time.Time{}}
}

func randomSecret() (string, error) {
	b := make([]byte, localSecretBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (l *LocalSignIn) NewCode() (string, time.Time, error) {
	code, err := randomSecret()
	if err != nil {
		return "", time.Time{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.dropExpiredCodesLocked(now)
	if len(l.codes) >= maxLocalCodes {
		return "", time.Time{}, ErrTooManyLocalCodes
	}
	exp := now.Add(LocalCodeTTL)
	l.codes = append(l.codes, localEntry{hash: sha256.Sum256([]byte(code)), expires: exp})
	return code, exp, nil
}

func (l *LocalSignIn) Exchange(code string) (string, time.Time, bool) {
	if len(code) != base64.RawURLEncoding.EncodedLen(localSecretBytes) {
		return "", time.Time{}, false
	}
	sum := sha256.Sum256([]byte(code))
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.dropExpiredCodesLocked(now)
	found := -1
	for i := range l.codes {
		if subtle.ConstantTimeCompare(sum[:], l.codes[i].hash[:]) == 1 {
			found = i
		}
	}
	if found < 0 {
		return "", time.Time{}, false
	}
	l.codes = append(l.codes[:found], l.codes[found+1:]...)
	secret, err := randomSecret()
	if err != nil {
		return "", time.Time{}, false
	}
	token := LocalSessionPrefix + secret
	l.dropExpiredSessionsLocked(now)
	if len(l.sessions) >= maxLocalSessions {
		l.dropOldestSessionLocked()
	}
	exp := now.Add(LocalSessionTTL)
	l.sessions[sha256.Sum256([]byte(token))] = exp
	return token, exp, true
}

func (l *LocalSignIn) session(token string) (time.Time, bool) {
	if l == nil || !strings.HasPrefix(token, LocalSessionPrefix) {
		return time.Time{}, false
	}
	sum := sha256.Sum256([]byte(token))
	l.mu.Lock()
	defer l.mu.Unlock()
	exp, ok := l.sessions[sum]
	if !ok {
		return time.Time{}, false
	}
	if !l.now().Before(exp) {
		delete(l.sessions, sum)
		return time.Time{}, false
	}
	return exp, true
}

func (l *LocalSignIn) dropExpiredCodesLocked(now time.Time) {
	kept := l.codes[:0]
	for _, c := range l.codes {
		if now.Before(c.expires) {
			kept = append(kept, c)
		}
	}
	l.codes = kept
}

func (l *LocalSignIn) dropExpiredSessionsLocked(now time.Time) {
	for h, exp := range l.sessions {
		if !now.Before(exp) {
			delete(l.sessions, h)
		}
	}
}

func (l *LocalSignIn) dropOldestSessionLocked() {
	var (
		oldest [sha256.Size]byte
		at     time.Time
		first  = true
	)
	for h, exp := range l.sessions {
		if first || exp.Before(at) {
			oldest, at, first = h, exp, false
		}
	}
	if !first {
		delete(l.sessions, oldest)
	}
}

type savedSession struct {
	Hash      string `json:"sha256"`
	ExpiresNs int64  `json:"expires_ns"`
}

func (l *LocalSignIn) SaveSessions(path string) error {
	l.mu.Lock()
	now := l.now()
	l.dropExpiredSessionsLocked(now)
	out := make([]savedSession, 0, len(l.sessions))
	for h, exp := range l.sessions {
		out = append(out, savedSession{Hash: hex.EncodeToString(h[:]), ExpiresNs: exp.UnixNano()})
	}
	l.mu.Unlock()
	raw, err := json.Marshal(out)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (l *LocalSignIn) LoadSessions(path string) error {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	removeErr := os.Remove(path)
	var saved []savedSession
	if err := json.Unmarshal(raw, &saved); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for _, s := range saved {
		b, err := hex.DecodeString(s.Hash)
		exp := time.Unix(0, s.ExpiresNs)
		if err != nil || len(b) != sha256.Size || !now.Before(exp) || exp.After(now.Add(LocalSessionTTL)) {
			continue
		}
		if len(l.sessions) >= maxLocalSessions {
			break
		}
		var h [sha256.Size]byte
		copy(h[:], b)
		l.sessions[h] = exp
	}
	return removeErr
}
