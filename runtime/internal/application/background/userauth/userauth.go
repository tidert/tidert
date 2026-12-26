package userauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type UserToken struct {
	UserID       string `gorm:"size:128;primaryKey"`
	RefreshToken string `gorm:"type:text"`
	APIKey       string `gorm:"type:text"`
	AccessToken  string `gorm:"type:text"`
	ExpiresAt    time.Time
	UpdatedAt    time.Time
	OwnSession   bool `gorm:"not null;default:false"`
}

func (UserToken) TableName() string { return "bg_user_token" }

type Store struct{ db *gorm.DB }

func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

func (s *Store) Migrate() error { return s.db.AutoMigrate(&UserToken{}) }

func (s *Store) Get(ctx context.Context, userID string) (UserToken, bool) {
	var row UserToken
	if err := s.db.WithContext(ctx).First(&row, "user_id = ?", userID).Error; err != nil {
		return UserToken{}, false
	}
	return row, true
}

func (s *Store) Upsert(ctx context.Context, t UserToken) error {
	t.UpdatedAt = time.Now().UTC()
	cols := []string{"updated_at"}
	if t.AccessToken != "" {
		cols = append(cols, "access_token", "expires_at")
	}
	if t.RefreshToken != "" {
		cols = append(cols, "refresh_token", "own_session")
	}
	if t.APIKey != "" {
		cols = append(cols, "api_key")
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns(cols),
	}).Create(&t).Error
}

type TokenResult struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	UserID       string `json:"user_id"`
}

type Client struct {
	base       string
	refreshURL string
	hc         *http.Client
}

func NewClient(authURL string) *Client {
	return &Client{
		base: strings.TrimRight(authURL, "/"),
		hc:   &http.Client{Timeout: 15 * time.Second},
	}
}

func (c *Client) WithRefreshURL(u string) *Client {
	c.refreshURL = strings.TrimSpace(u)
	return c
}

func (c *Client) Refresh(ctx context.Context, refreshToken string) (TokenResult, error) {
	body, _ := json.Marshal(map[string]string{"refresh_token": refreshToken})
	target := c.base + "/auth/refresh"
	if c.refreshURL != "" {
		target = c.refreshURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return TokenResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return TokenResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return TokenResult{}, fmt.Errorf("%w: status %d", ErrRefreshRefused, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return TokenResult{}, fmt.Errorf("auth refresh: status %d", resp.StatusCode)
	}
	var out TokenResult
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return TokenResult{}, fmt.Errorf("auth refresh: decode: %w", err)
	}
	if out.AccessToken == "" {
		return TokenResult{}, fmt.Errorf("auth refresh: empty access token")
	}
	return out, nil
}

func (c *Client) Fork(ctx context.Context, refreshToken, device string) (TokenResult, error) {
	body, _ := json.Marshal(map[string]string{"refresh_token": refreshToken, "device": device})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/auth/sessions/fork", bytes.NewReader(body))
	if err != nil {
		return TokenResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return TokenResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return TokenResult{}, fmt.Errorf("%w: status %d", ErrRefreshRefused, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return TokenResult{}, fmt.Errorf("auth fork: status %d", resp.StatusCode)
	}
	var out TokenResult
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return TokenResult{}, fmt.Errorf("auth fork: decode: %w", err)
	}
	if out.RefreshToken == "" || out.RefreshToken == refreshToken {
		return TokenResult{}, fmt.Errorf("auth fork: no session of its own")
	}
	return out, nil
}

func (c *Client) ExchangeAPIKey(ctx context.Context, apiKey string) (TokenResult, error) {
	body, _ := json.Marshal(map[string]string{"api_key": apiKey})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/auth/keys/token", bytes.NewReader(body))
	if err != nil {
		return TokenResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return TokenResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return TokenResult{}, fmt.Errorf("auth keys/token: status %d", resp.StatusCode)
	}
	var out TokenResult
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return TokenResult{}, fmt.Errorf("auth keys/token: decode: %w", err)
	}
	if out.AccessToken == "" {
		return TokenResult{}, fmt.Errorf("auth keys/token: empty access token")
	}
	return out, nil
}

var ErrRefreshRefused = errors.New("auth refresh: refused")

const refreshMargin = 90 * time.Second

const noExpiryReuse = 55 * time.Minute

type Manager struct {
	store  *Store
	client *Client

	mu      sync.Mutex
	mem     map[string]UserToken
	refresh sync.Map
}

func NewManager(store *Store, client *Client) *Manager {
	return &Manager{store: store, client: client, mem: map[string]UserToken{}}
}

func (m *Manager) Save(ctx context.Context, userID, refreshToken string) error {
	if userID == "" || refreshToken == "" {
		return nil
	}
	if err := m.store.Upsert(ctx, UserToken{UserID: userID, RefreshToken: refreshToken, OwnSession: true}); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.mem, userID)
	m.mu.Unlock()
	return nil
}

func (m *Manager) SaveAPIKey(ctx context.Context, userID, apiKey string) error {
	if userID == "" || apiKey == "" {
		return nil
	}
	if err := m.store.Upsert(ctx, UserToken{UserID: userID, APIKey: apiKey}); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.mem, userID)
	m.mu.Unlock()
	return nil
}

func (m *Manager) Token(ctx context.Context, userID string) (string, error) {
	if userID == "" {
		return "", nil
	}
	m.mu.Lock()
	cached, ok := m.mem[userID]
	m.mu.Unlock()
	if !ok {
		row, found := m.store.Get(ctx, userID)
		if !found {
			return "", nil
		}
		cached = row
	}
	if cached.AccessToken != "" && time.Until(cached.ExpiresAt) > refreshMargin {
		return cached.AccessToken, nil
	}
	lock, _ := m.refresh.LoadOrStore(userID, &sync.Mutex{})
	lock.(*sync.Mutex).Lock()
	defer lock.(*sync.Mutex).Unlock()
	m.mu.Lock()
	if latest, ok := m.mem[userID]; ok {
		cached = latest
	}
	m.mu.Unlock()
	if cached.AccessToken != "" && time.Until(cached.ExpiresAt) > refreshMargin {
		return cached.AccessToken, nil
	}

	var res TokenResult
	var err error
	switch {
	case cached.APIKey != "":
		res, err = m.client.ExchangeAPIKey(ctx, cached.APIKey)
	case cached.RefreshToken != "":
		res, err = m.client.Refresh(ctx, cached.RefreshToken)
	default:
		return "", nil
	}
	if err != nil {
		if errors.Is(err, ErrRefreshRefused) && cached.APIKey == "" && cached.RefreshToken != "" {
			m.store.db.WithContext(ctx).Model(&UserToken{}).Where("user_id = ? AND refresh_token = ?", userID, cached.RefreshToken).Update("refresh_token", "")
			cached.RefreshToken = ""
			m.mu.Lock()
			m.mem[userID] = cached
			m.mu.Unlock()
		}
		if cached.AccessToken != "" && time.Now().Before(cached.ExpiresAt) {
			return cached.AccessToken, nil
		}
		return "", err
	}
	next := UserToken{
		UserID:       userID,
		APIKey:       cached.APIKey,
		RefreshToken: res.RefreshToken,
		AccessToken:  res.AccessToken,
		ExpiresAt:    time.Now().Add(time.Duration(res.ExpiresIn) * time.Second),
	}
	if res.ExpiresIn <= 0 {
		next.ExpiresAt = time.Now().Add(noExpiryReuse)
	}
	if next.RefreshToken == "" {
		next.RefreshToken = cached.RefreshToken
	}
	_ = m.store.Upsert(ctx, next)
	m.mu.Lock()
	m.mem[userID] = next
	m.mu.Unlock()
	return next.AccessToken, nil
}

func (m *Manager) SeparateSessions(ctx context.Context, device string) (int, error) {
	var rows []UserToken
	if err := m.store.db.WithContext(ctx).Where("refresh_token <> '' AND (api_key = '' OR api_key IS NULL) AND own_session = ?", false).Find(&rows).Error; err != nil {
		return 0, err
	}
	done := 0
	for _, row := range rows {
		lock, _ := m.refresh.LoadOrStore(row.UserID, &sync.Mutex{})
		lock.(*sync.Mutex).Lock()
		res, err := m.client.Fork(ctx, row.RefreshToken, device)
		switch {
		case err == nil:
			m.store.db.WithContext(ctx).Model(&UserToken{}).Where("user_id = ? AND refresh_token = ?", row.UserID, row.RefreshToken).
				Updates(map[string]any{"refresh_token": res.RefreshToken, "own_session": true, "updated_at": time.Now().UTC()})
			done++
		case errors.Is(err, ErrRefreshRefused):
			m.store.db.WithContext(ctx).Model(&UserToken{}).Where("user_id = ? AND refresh_token = ?", row.UserID, row.RefreshToken).Update("refresh_token", "")
		}
		m.mu.Lock()
		delete(m.mem, row.UserID)
		m.mu.Unlock()
		lock.(*sync.Mutex).Unlock()
	}
	return done, nil
}
