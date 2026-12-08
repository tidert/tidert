package mcpservers

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/transport/server/mcpoauth"
)

var (
	ErrNotFound    = errors.New("mcpservers: server not found")
	ErrConflict    = errors.New("mcpservers: a server with this id already exists")
	ErrInvalidID   = errors.New("mcpservers: invalid server id")
	ErrInvalidSpec = errors.New("mcpservers: invalid server spec")
)

var idRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,127}$`)

func NormalizeID(id string) (string, error) {
	n := strings.ToLower(strings.TrimSpace(id))
	if !idRE.MatchString(n) {
		return "", ErrInvalidID
	}
	return n, nil
}

type Spec struct {
	ServerID    string
	DisplayName string
	Source      string
	Transport   string
	Command     string
	Args        []string
	URL         string
	Env         map[string]string
	Secrets     map[string]string
	AuthType    string
	Package     string
}

type ManagedServer struct {
	ID          string            `json:"id"`
	UserID      string            `json:"user_id"`
	ServerID    string            `json:"server_id"`
	DisplayName string            `json:"display_name"`
	Source      string            `json:"source"`
	Transport   string            `json:"transport"`
	Command     string            `json:"command,omitempty"`
	Args        []string          `json:"args,omitempty"`
	URL         string            `json:"url,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	SecretKeys  []string          `json:"secret_keys"`
	AuthType    string            `json:"auth_type,omitempty"`
	Package     string            `json:"package,omitempty"`
	CreatedAt   time.Time         `json:"created_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
}

type Store struct {
	db     *gorm.DB
	sealer *mcpoauth.Sealer
}

func NewStore(db *gorm.DB, sealer *mcpoauth.Sealer) *Store {
	return &Store{db: db, sealer: sealer}
}

func (s *Store) secretKeys(sealed []byte) []string {
	m, err := s.openSecrets(sealed)
	if err != nil || len(m) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (s *Store) toView(r models.ManagedMCPServer) ManagedServer {
	return ManagedServer{
		ID: r.ID, UserID: r.UserID, ServerID: r.ServerID, DisplayName: r.DisplayName,
		Source: r.Source, Transport: r.Transport, Command: r.Command, Args: r.Args,
		URL: r.URL, Env: r.Env, SecretKeys: s.secretKeys(r.Secrets), AuthType: r.AuthType,
		Package: r.Package, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func (s *Store) sealSecrets(secrets map[string]string) ([]byte, error) {
	if len(secrets) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(secrets)
	if err != nil {
		return nil, err
	}
	enc, err := s.sealer.Seal(raw)
	if err != nil {
		return nil, err
	}
	return []byte(enc), nil
}

func (s *Store) openSecrets(sealed []byte) (map[string]string, error) {
	if len(sealed) == 0 {
		return map[string]string{}, nil
	}
	raw, err := s.sealer.Open(string(sealed))
	if err != nil {
		return nil, err
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func validate(spec *Spec) (string, error) {
	id, err := NormalizeID(spec.ServerID)
	if err != nil {
		return "", err
	}
	transport := strings.TrimSpace(spec.Transport)
	if transport == "" {
		transport = "stdio"
	}
	switch transport {
	case "stdio":
		if strings.TrimSpace(spec.Command) == "" {
			return "", ErrInvalidSpec
		}
	case "streamable_http", "sse", "http":
		if strings.TrimSpace(spec.URL) == "" {
			return "", ErrInvalidSpec
		}
		if transport == "http" {
			transport = "streamable_http"
		}
	default:
		return "", ErrInvalidSpec
	}
	spec.ServerID = id
	spec.Transport = transport
	return id, nil
}

func (s *Store) Install(ctx context.Context, userID string, spec Spec) (ManagedServer, error) {
	id, err := validate(&spec)
	if err != nil {
		return ManagedServer{}, err
	}
	taken, err := s.exists(ctx, userID, id)
	if err != nil {
		return ManagedServer{}, err
	}
	if taken {
		return ManagedServer{}, ErrConflict
	}
	sealed, err := s.sealSecrets(spec.Secrets)
	if err != nil {
		return ManagedServer{}, err
	}
	now := time.Now().UTC()
	row := models.ManagedMCPServer{
		ID: uuid.NewString(), UserID: userID, ServerID: id,
		DisplayName: strings.TrimSpace(spec.DisplayName), Source: spec.Source,
		Transport: spec.Transport, Command: strings.TrimSpace(spec.Command), Args: spec.Args,
		URL: strings.TrimSpace(spec.URL), Env: spec.Env, Secrets: sealed,
		AuthType: spec.AuthType, Package: spec.Package, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return ManagedServer{}, err
	}
	return s.toView(row), nil
}

func (s *Store) List(ctx context.Context, userID string) ([]ManagedServer, error) {
	var rows []models.ManagedMCPServer
	if err := s.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("updated_at DESC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]ManagedServer, len(rows))
	for i := range rows {
		out[i] = s.toView(rows[i])
	}
	return out, nil
}

func (s *Store) Get(ctx context.Context, userID, serverID string) (ManagedServer, bool, error) {
	row, found, err := s.row(ctx, userID, serverID)
	if err != nil || !found {
		return ManagedServer{}, found, err
	}
	return s.toView(row), true, nil
}

type Patch struct {
	DisplayName *string
	Transport   *string
	Command     *string
	Args        *[]string
	URL         *string
	Env         *map[string]string
	Secrets     *map[string]string
	AuthType    *string
}

func (s *Store) Update(ctx context.Context, userID, serverID string, p Patch) (ManagedServer, error) {
	row, found, err := s.row(ctx, userID, serverID)
	if err != nil {
		return ManagedServer{}, err
	}
	if !found {
		return ManagedServer{}, ErrNotFound
	}
	if p.DisplayName != nil {
		row.DisplayName = strings.TrimSpace(*p.DisplayName)
	}
	if p.Transport != nil {
		row.Transport = strings.TrimSpace(*p.Transport)
	}
	if p.Command != nil {
		row.Command = strings.TrimSpace(*p.Command)
	}
	if p.Args != nil {
		row.Args = *p.Args
	}
	if p.URL != nil {
		row.URL = strings.TrimSpace(*p.URL)
	}
	if p.Env != nil {
		row.Env = *p.Env
	}
	if p.AuthType != nil {
		row.AuthType = strings.TrimSpace(*p.AuthType)
	}
	if p.Secrets != nil {
		sealed, err := s.sealSecrets(*p.Secrets)
		if err != nil {
			return ManagedServer{}, err
		}
		row.Secrets = sealed
	}
	check := Spec{ServerID: row.ServerID, Transport: row.Transport, Command: row.Command, URL: row.URL}
	if _, err := validate(&check); err != nil {
		return ManagedServer{}, err
	}
	row.Transport = check.Transport
	row.UpdatedAt = time.Now().UTC()
	if err := s.db.WithContext(ctx).Save(&row).Error; err != nil {
		return ManagedServer{}, err
	}
	return s.toView(row), nil
}

func (s *Store) Delete(ctx context.Context, userID, serverID string) error {
	id, err := NormalizeID(serverID)
	if err != nil {
		return ErrNotFound
	}
	res := s.db.WithContext(ctx).
		Where("user_id = ? AND server_id = ?", userID, id).
		Delete(&models.ManagedMCPServer{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) Reveal(ctx context.Context, userID, serverID string) (ManagedServer, map[string]string, bool, error) {
	row, found, err := s.row(ctx, userID, serverID)
	if err != nil || !found {
		return ManagedServer{}, nil, found, err
	}
	secrets, err := s.openSecrets(row.Secrets)
	if err != nil {
		return ManagedServer{}, nil, true, err
	}
	return s.toView(row), secrets, true, nil
}

func (s *Store) row(ctx context.Context, userID, serverID string) (models.ManagedMCPServer, bool, error) {
	id, err := NormalizeID(serverID)
	if err != nil {
		return models.ManagedMCPServer{}, false, nil
	}
	var row models.ManagedMCPServer
	err = s.db.WithContext(ctx).
		Where("user_id = ? AND server_id = ?", userID, id).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return models.ManagedMCPServer{}, false, nil
	}
	if err != nil {
		return models.ManagedMCPServer{}, false, err
	}
	return row, true, nil
}

func (s *Store) exists(ctx context.Context, userID, serverID string) (bool, error) {
	var count int64
	if err := s.db.WithContext(ctx).Model(&models.ManagedMCPServer{}).
		Where("user_id = ? AND server_id = ?", userID, serverID).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}
