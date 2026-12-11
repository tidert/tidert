// Package kb is the knowledge-base control plane: scope resolution, the KB
// registry and KB↔agent grants. It only touches the SQL registry — never the
// vector store or any heavy compute (those stay in the worker), so nothing here
// runs on the agent loop.
package kb

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	persistdb "github.com/tidert/tidert/runtime/internal/infrastructure/persistence/db"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

var (
	ErrNotFound  = errors.New("kb: not found")
	ErrForbidden = errors.New("kb: not in this scope")
	ErrBadInput  = errors.New("kb: invalid input")
)

// Scope identifies who owns a KB. Only "user:<id>" and "team:<id>" today; a new
// prefix (dept/org) extends the model without a refactor.
type Scope string

func UserScope(userID string) Scope { return Scope("user:" + userID) }
func TeamScope(teamID string) Scope { return Scope("team:" + teamID) }

func (s Scope) kind() string {
	if i := strings.IndexByte(string(s), ':'); i >= 0 {
		return string(s)[:i]
	}
	return ""
}

func (s Scope) valid() bool {
	k := s.kind()
	return (k == "user" || k == "team") && len(string(s)) > len(k)+1
}

type Store struct{ db *gorm.DB }

func New(db *gorm.DB) *Store { return &Store{db: db} }

// scopesFor returns every scope the user can reach: their own user scope plus a
// team scope for each team they belong to. This is the ONLY authority on
// reachability — resolved server-side from the caller, never from the request.
func (s *Store) scopesFor(ctx context.Context, userID string) ([]Scope, error) {
	if userID == "" {
		return nil, ErrForbidden
	}
	out := []Scope{UserScope(userID)}
	if persistdb.Absent(s.db, "team_members", "user_id", userID) {
		return out, nil
	}
	var teamIDs []string
	if err := s.db.WithContext(ctx).
		Model(&models.TeamMember{}).
		Where("user_id = ? AND status = ?", userID, "active").
		Pluck("team_id", &teamIDs).Error; err != nil {
		return nil, err
	}
	for _, t := range teamIDs {
		out = append(out, TeamScope(t))
	}
	return out, nil
}

func contains(scopes []Scope, want Scope) bool {
	for _, s := range scopes {
		if s == want {
			return true
		}
	}
	return false
}

// CanReach reports whether the caller belongs to the KB's owner scope. Every
// read/write path goes through this before anything else.
func (s *Store) CanReach(ctx context.Context, userID string, ownerScope Scope) (bool, error) {
	scopes, err := s.scopesFor(ctx, userID)
	if err != nil {
		return false, err
	}
	return contains(scopes, ownerScope), nil
}

func (s *Store) Create(ctx context.Context, userID string, ownerScope Scope, name, embedModel string, dim int) (*models.KnowledgeBase, error) {
	name = strings.TrimSpace(name)
	if name == "" || !ownerScope.valid() {
		return nil, ErrBadInput
	}
	ok, err := s.CanReach(ctx, userID, ownerScope)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrForbidden
	}
	row := &models.KnowledgeBase{
		ID:         uuid.NewString(),
		Name:       name,
		OwnerScope: string(ownerScope),
		EmbedModel: embedModel,
		Dim:        dim,
		Backend:    "qdrant",
		CreatedBy:  userID,
		CreatedAt:  time.Now(),
		UpdatedAt:  time.Now(),
	}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		return nil, err
	}
	return row, nil
}

// List returns the KBs across every scope the caller can reach.
func (s *Store) List(ctx context.Context, userID string) ([]models.KnowledgeBase, error) {
	scopes, err := s.scopesFor(ctx, userID)
	if err != nil {
		return nil, err
	}
	strs := make([]string, len(scopes))
	for i, sc := range scopes {
		strs[i] = string(sc)
	}
	var out []models.KnowledgeBase
	if err := s.db.WithContext(ctx).
		Where("owner_scope IN ?", strs).
		Order("created_at").Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// Get returns a KB only if the caller can reach its scope (404, not 403, when
// out of scope: an unreachable KB must not even be acknowledgeable).
func (s *Store) Get(ctx context.Context, userID, kbID string) (*models.KnowledgeBase, error) {
	var row models.KnowledgeBase
	if err := s.db.WithContext(ctx).First(&row, "id = ?", kbID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	ok, err := s.CanReach(ctx, userID, Scope(row.OwnerScope))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNotFound
	}
	return &row, nil
}

func (s *Store) Delete(ctx context.Context, userID, kbID string) error {
	if _, err := s.Get(ctx, userID, kbID); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("kb_id = ?", kbID).Delete(&models.KBGrant{}).Error; err != nil {
			return err
		}
		if err := tx.Where("kb_id = ?", kbID).Delete(&models.KBDocument{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.KnowledgeBase{}, "id = ?", kbID).Error
	})
}

// Rename changes a KB's display name (scope-checked: 404 when out of scope).
func (s *Store) Rename(ctx context.Context, userID, kbID, name string) error {
	if _, err := s.Get(ctx, userID, kbID); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Model(&models.KnowledgeBase{}).
		Where("id = ?", kbID).
		Updates(map[string]any{"name": name, "updated_at": time.Now()}).Error
}

// SetGrants replaces the set of agents attached to a KB (within-workspace
// selector, only after the caller is confirmed in the KB's scope).
func (s *Store) SetGrants(ctx context.Context, userID, kbID string, appIDs []string) error {
	if _, err := s.Get(ctx, userID, kbID); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("kb_id = ?", kbID).Delete(&models.KBGrant{}).Error; err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, app := range appIDs {
			app = strings.TrimSpace(app)
			if app == "" || seen[app] {
				continue
			}
			seen[app] = true
			g := &models.KBGrant{KBID: kbID, AppID: app, Mode: "read", GrantedBy: userID, CreatedAt: time.Now()}
			if err := tx.Create(g).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) Grants(ctx context.Context, userID, kbID string) ([]models.KBGrant, error) {
	if _, err := s.Get(ctx, userID, kbID); err != nil {
		return nil, err
	}
	var out []models.KBGrant
	if err := s.db.WithContext(ctx).Where("kb_id = ?", kbID).Order("app_id").Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// Usage sums indexed bytes, documents and KBs across every scope the caller can
// reach — the basis for real-time quota display and enforcement.
func (s *Store) Usage(ctx context.Context, userID string) (bytes int64, docs int64, kbs int64, err error) {
	scopes, err := s.scopesFor(ctx, userID)
	if err != nil {
		return 0, 0, 0, err
	}
	strs := make([]string, len(scopes))
	for i, sc := range scopes {
		strs[i] = string(sc)
	}
	var kbIDs []string
	if err = s.db.WithContext(ctx).Model(&models.KnowledgeBase{}).
		Where("owner_scope IN ?", strs).Pluck("id", &kbIDs).Error; err != nil {
		return 0, 0, 0, err
	}
	kbs = int64(len(kbIDs))
	if kbs == 0 {
		return 0, 0, 0, nil
	}
	var agg struct {
		Bytes int64
		Docs  int64
	}
	if err = s.db.WithContext(ctx).Model(&models.KBDocument{}).
		Select("COALESCE(SUM(bytes),0) AS bytes, COUNT(*) AS docs").
		Where("kb_id IN ?", kbIDs).Scan(&agg).Error; err != nil {
		return 0, 0, 0, err
	}
	return agg.Bytes, agg.Docs, kbs, nil
}

// GrantedKB is a KB an agent may read, with the scope needed to resolve its
// vector namespace.
type GrantedKB struct {
	ID         string
	OwnerScope string
}

// GrantedKBsFull is the runtime resolver used by the agent's knowledge tool:
// the KBs (id + scope) a given agent may read for this caller. Enforcement order
// — reachable scopes first, then grants — so a builtin app_id can never reach
// another tenant's KB.
func (s *Store) GrantedKBsFull(ctx context.Context, userID, appID string) ([]GrantedKB, error) {
	if userID != "" && persistdb.Absent(s.db, "kb_grants", "app_id", appID) {
		return nil, nil
	}
	scopes, err := s.scopesFor(ctx, userID)
	if err != nil {
		return nil, err
	}
	strs := make([]string, len(scopes))
	for i, sc := range scopes {
		strs[i] = string(sc)
	}
	var rows []struct {
		KBID       string
		OwnerScope string
	}
	if err := s.db.WithContext(ctx).
		Model(&models.KBGrant{}).
		Select("kb_grants.kb_id AS kb_id, knowledge_bases.owner_scope AS owner_scope").
		Joins("JOIN knowledge_bases ON knowledge_bases.id = kb_grants.kb_id").
		Where("kb_grants.app_id = ? AND knowledge_bases.owner_scope IN ?", appID, strs).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]GrantedKB, len(rows))
	for i, r := range rows {
		out[i] = GrantedKB{ID: r.KBID, OwnerScope: r.OwnerScope}
	}
	return out, nil
}

// GrantedKBs is the runtime resolver: the KB ids a given agent may read for this
// caller. Enforcement order — reachable scopes first, then grants — so a builtin
// app_id can never reach another tenant's KB. One indexed lookup; safe to cache
// per session upstream.
func (s *Store) GrantedKBs(ctx context.Context, userID, appID string) ([]string, error) {
	if userID != "" && persistdb.Absent(s.db, "kb_grants", "app_id", appID) {
		return nil, nil
	}
	scopes, err := s.scopesFor(ctx, userID)
	if err != nil {
		return nil, err
	}
	strs := make([]string, len(scopes))
	for i, sc := range scopes {
		strs[i] = string(sc)
	}
	var ids []string
	if err := s.db.WithContext(ctx).
		Model(&models.KBGrant{}).
		Joins("JOIN knowledge_bases ON knowledge_bases.id = kb_grants.kb_id").
		Where("kb_grants.app_id = ? AND knowledge_bases.owner_scope IN ?", appID, strs).
		Pluck("kb_grants.kb_id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}
