package publicapi

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

var (
	ErrTooSoon     = errors.New("publicapi: a code was just sent")
	ErrTooMany     = errors.New("publicapi: too many codes asked")
	ErrBadCode     = errors.New("publicapi: wrong or expired code")
	ErrBadSession  = errors.New("publicapi: signed out")
	ErrMethodOff   = errors.New("publicapi: sign-in method not enabled")
	ErrClaimsLarge = errors.New("publicapi: claims too large")
)

const (
	CodeLifetime = 10 * time.Minute
	CodeAttempts = 5
	codeGap      = 30 * time.Second
	codesPerHour = 5
	// ProjectCodesPerHour caps the codes one project sends, whatever the
	// addresses (no one can use an app to mail strangers in bulk).
	ProjectCodesPerHour = 300
	ticketLifetime      = 2 * time.Minute
	// TicketLifetime: how long a one-time sign-in ticket can be redeemed.
	TicketLifetime  = ticketLifetime
	SessionLifetime = 60 * 24 * time.Hour
	maxClaimsBytes  = 1000

	SignInEmail  = "email"
	SignInGoogle = "google"
)

// SignInMethods lists how end users of the project may sign in.
func SignInMethods(p *models.PublicProject) []string {
	var s struct {
		SignIn []string `json:"sign_in"`
	}
	_ = json.Unmarshal([]byte(p.Settings), &s)
	var out []string
	for _, m := range s.SignIn {
		if m == SignInEmail || m == SignInGoogle {
			out = append(out, m)
		}
	}
	return out
}

func AllowsSignIn(p *models.PublicProject, method string) bool {
	for _, m := range SignInMethods(p) {
		if m == method {
			return true
		}
	}
	return false
}

// NormalizeEmail returns the lowercase bare address, or "" when it is not one.
func NormalizeEmail(raw string) string {
	a, err := mail.ParseAddress(strings.TrimSpace(raw))
	if err != nil || a.Name != "" || len(a.Address) > 320 || !strings.Contains(a.Address, "@") {
		return ""
	}
	return strings.ToLower(a.Address)
}

// EmailExternalID is the account of an address: e-mail codes and Google land
// on the same account when the address is the same.
func EmailExternalID(email string) string { return "email:" + email }

func secretHash(key []byte, parts ...string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(mac.Sum(nil))
}

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func newID() string { return strings.ReplaceAll(uuid.NewString(), "-", "") }

// StartCode makes a 6-digit code for target ("email:<address>"), replacing the
// previous one. At most one every 30 s and five an hour per target.
func (s *Store) StartCode(ctx context.Context, key []byte, projectID, target string) (string, error) {
	now := time.Now()
	var recent []models.PublicSignInCode
	if err := s.db.WithContext(ctx).Where("project_id = ? AND target = ? AND created_at > ?", projectID, target, now.Add(-time.Hour)).
		Order("created_at desc").Find(&recent).Error; err != nil {
		return "", err
	}
	if len(recent) > 0 && now.Sub(recent[0].CreatedAt) < codeGap {
		return "", ErrTooSoon
	}
	if len(recent) >= codesPerHour {
		return "", ErrTooMany
	}
	var sent int64
	if err := s.db.WithContext(ctx).Model(&models.PublicSignInCode{}).
		Where("project_id = ? AND target <> ? AND created_at > ?", projectID, "ticket", now.Add(-time.Hour)).Count(&sent).Error; err != nil {
		return "", err
	}
	if sent >= ProjectCodesPerHour {
		return "", ErrTooMany
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	code := fmt.Sprintf("%06d", n.Int64())
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.PublicSignInCode{}).Where("project_id = ? AND target = ? AND expires_at > ?", projectID, target, now).
			Update("expires_at", now).Error; err != nil {
			return err
		}
		return tx.Create(&models.PublicSignInCode{
			ID: newID(), ProjectID: projectID, Target: target, Hash: secretHash(key, projectID, target, code),
			ExpiresAt: now.Add(CodeLifetime), CreatedAt: now,
		}).Error
	})
	if err != nil {
		return "", err
	}
	return code, nil
}

func (s *Store) CheckCode(ctx context.Context, key []byte, projectID, target, code string) error {
	code = strings.TrimSpace(code)
	var c models.PublicSignInCode
	err := s.db.WithContext(ctx).Where("project_id = ? AND target = ? AND expires_at > ?", projectID, target, time.Now()).
		Order("created_at desc").First(&c).Error
	if err != nil {
		return ErrBadCode
	}
	try := s.db.WithContext(ctx).Model(&models.PublicSignInCode{}).Where("id = ? AND attempts < ?", c.ID, CodeAttempts).Update("attempts", gorm.Expr("attempts + 1"))
	if try.Error != nil || try.RowsAffected == 0 {
		return ErrBadCode
	}
	if !hmac.Equal([]byte(c.Hash), []byte(secretHash(key, projectID, target, code))) {
		return ErrBadCode
	}
	res := s.db.WithContext(ctx).Model(&models.PublicSignInCode{}).Where("id = ? AND expires_at > ?", c.ID, time.Now()).
		Update("expires_at", time.Now())
	if res.Error != nil || res.RowsAffected == 0 {
		return ErrBadCode
	}
	return nil
}

// CreateTicket: a one-time ticket a browser trades for a session after a redirect.
func (s *Store) CreateTicket(ctx context.Context, key []byte, projectID, endUserID string) (string, error) {
	raw := randomToken(24)
	now := time.Now()
	err := s.db.WithContext(ctx).Create(&models.PublicSignInCode{
		ID: newID(), ProjectID: projectID, Target: "ticket", Hash: secretHash(key, projectID, "ticket", raw),
		EndUserID: endUserID, ExpiresAt: now.Add(ticketLifetime), CreatedAt: now,
	}).Error
	return raw, err
}

func (s *Store) RedeemTicket(ctx context.Context, key []byte, projectID, raw string) (string, error) {
	h := secretHash(key, projectID, "ticket", strings.TrimSpace(raw))
	var c models.PublicSignInCode
	if err := s.db.WithContext(ctx).Where("hash = ? AND project_id = ? AND target = ? AND expires_at > ?", h, projectID, "ticket", time.Now()).
		First(&c).Error; err != nil {
		return "", ErrBadCode
	}
	res := s.db.WithContext(ctx).Model(&models.PublicSignInCode{}).Where("id = ? AND expires_at > ?", c.ID, time.Now()).Update("expires_at", time.Now())
	if res.Error != nil || res.RowsAffected == 0 {
		return "", ErrBadCode
	}
	return c.EndUserID, nil
}

// PruneCodes drops codes and tickets expired for a day.
func (s *Store) PruneCodes(ctx context.Context) {
	s.db.WithContext(ctx).Where("expires_at < ?", time.Now().Add(-24*time.Hour)).Delete(&models.PublicSignInCode{})
	s.db.WithContext(ctx).Where("expires_at < ? OR revoked_at < ?", time.Now(), time.Now().Add(-7*24*time.Hour)).Delete(&models.PublicEndUserSession{})
}

// CreateSession signs an end user in; the raw refresh token is returned once.
func (s *Store) CreateSession(ctx context.Context, key []byte, projectID, endUserID string) (string, error) {
	raw := "eur_" + randomToken(32)
	now := time.Now()
	err := s.db.WithContext(ctx).Create(&models.PublicEndUserSession{
		ID: newID(), ProjectID: projectID, EndUserID: endUserID, Hash: secretHash(key, "session", raw),
		ExpiresAt: now.Add(SessionLifetime), CreatedAt: now, LastUsedAt: &now,
	}).Error
	return raw, err
}

// RotateSession trades a refresh token for a new one. A token used twice was
// stolen or replayed: every session of that end user ends.
func (s *Store) RotateSession(ctx context.Context, key []byte, projectID, raw string) (endUserID, next string, err error) {
	var sess models.PublicEndUserSession
	if e := s.db.WithContext(ctx).Where("hash = ? AND project_id = ?", secretHash(key, "session", strings.TrimSpace(raw)), projectID).First(&sess).Error; e != nil {
		return "", "", ErrBadSession
	}
	now := time.Now()
	if sess.RevokedAt != nil {
		s.RevokeAll(ctx, projectID, sess.EndUserID)
		return "", "", ErrBadSession
	}
	if now.After(sess.ExpiresAt) {
		return "", "", ErrBadSession
	}
	res := s.db.WithContext(ctx).Model(&models.PublicEndUserSession{}).Where("id = ? AND revoked_at IS NULL", sess.ID).
		Updates(map[string]any{"revoked_at": now, "last_used_at": now})
	if res.Error != nil || res.RowsAffected == 0 {
		return "", "", ErrBadSession
	}
	next, err = s.CreateSession(ctx, key, projectID, sess.EndUserID)
	return sess.EndUserID, next, err
}

func (s *Store) RevokeSession(ctx context.Context, key []byte, projectID, raw string) {
	now := time.Now()
	s.db.WithContext(ctx).Model(&models.PublicEndUserSession{}).
		Where("hash = ? AND project_id = ? AND revoked_at IS NULL", secretHash(key, "session", strings.TrimSpace(raw)), projectID).
		Update("revoked_at", now)
}

func (s *Store) RevokeAll(ctx context.Context, projectID, endUserID string) {
	now := time.Now()
	s.db.WithContext(ctx).Model(&models.PublicEndUserSession{}).
		Where("project_id = ? AND end_user_id = ? AND revoked_at IS NULL", projectID, endUserID).Update("revoked_at", now)
}

// SetProfile records what a sign-in told about the person.
func (s *Store) SetProfile(ctx context.Context, endUserID, provider, name, picture string) {
	up := map[string]any{"provider": provider}
	if name = strings.TrimSpace(name); name != "" {
		up["name"] = truncate(name, 200)
	}
	if picture = strings.TrimSpace(picture); strings.HasPrefix(picture, "https://") {
		up["picture"] = truncate(picture, 1000)
	}
	s.db.WithContext(ctx).Model(&models.PublicEndUser{}).Where("id = ?", endUserID).Updates(up)
}

// ClaimsOf decodes an account's labels.
func ClaimsOf(u *models.PublicEndUser) map[string]any {
	out := map[string]any{}
	if u != nil && u.Claims != "" {
		_ = json.Unmarshal([]byte(u.Claims), &out)
	}
	return out
}

// SetClaims replaces an account's labels (a JSON object of at most 1000 bytes).
func (s *Store) SetClaims(ctx context.Context, projectID, endUserID string, claims map[string]any) error {
	raw, err := json.Marshal(claims)
	if err != nil {
		return ErrBadInput
	}
	if len(raw) > maxClaimsBytes {
		return ErrClaimsLarge
	}
	if claims == nil {
		raw = []byte("{}")
	}
	res := s.db.WithContext(ctx).Model(&models.PublicEndUser{}).Where("id = ? AND project_id = ?", endUserID, projectID).Update("claims", string(raw))
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
