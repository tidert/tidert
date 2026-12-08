package identity

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"
	"gorm.io/gorm"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

var (
	ErrNotFound    = errors.New("identity: not found")
	ErrForbidden   = errors.New("identity: not in this scope")
	ErrBadInput    = errors.New("identity: invalid input")
	ErrHandleTaken = errors.New("identity: handle already taken")
)

const maxHandleLen = 32

var reservedHandles = map[string]bool{
	"all": true, "tous": true, "here": true, "everyone": true, "channel": true,
	"team": true, "me": true, "you": true, "human": true, "system": true, "fluxrt": true,
}

func NormalizeHandle(s string) string {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "@"))
	var b strings.Builder
	dash := false
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		switch {
		case unicode.Is(unicode.Mn, r):
			continue
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if b.Len() > 0 && !dash {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > maxHandleLen {
		out = strings.Trim(out[:maxHandleLen], "-")
	}
	return out
}

func ValidHandle(h string) bool {
	return h != "" && h == NormalizeHandle(h) && !reservedHandles[h]
}

func UserScope(userID string) string { return "user:" + userID }
func TeamScope(teamID string) string { return "team:" + teamID }

type Store struct{ db *gorm.DB }

func New(db *gorm.DB) *Store { return &Store{db: db} }

func (s *Store) Scopes(ctx context.Context, userID string) ([]string, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, ErrForbidden
	}
	out := []string{UserScope(userID)}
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

func (s *Store) canReach(ctx context.Context, userID, scope string) error {
	scopes, err := s.Scopes(ctx, userID)
	if err != nil {
		return err
	}
	for _, sc := range scopes {
		if sc == scope {
			return nil
		}
	}
	return ErrForbidden
}

type Input struct {
	Handle    string
	Name      string
	Title     string
	Avatar    string
	Bio       string
	AppID     string
	AgentID   string
	Model     string
	Mode      string
	IsDefault bool
}

func (s *Store) Create(ctx context.Context, userID, scope string, in Input) (*models.AgentIdentity, error) {
	defer Touch(scope)
	handle := NormalizeHandle(in.Handle)
	name := strings.TrimSpace(in.Name)
	if !ValidHandle(handle) || name == "" || strings.TrimSpace(in.AppID) == "" {
		return nil, ErrBadInput
	}
	if err := s.canReach(ctx, userID, scope); err != nil {
		return nil, err
	}
	taken, err := s.handleTaken(ctx, scope, handle)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, ErrHandleTaken
	}
	row := &models.AgentIdentity{
		ID: uuid.NewString(), OwnerScope: scope, Handle: handle, Name: name,
		Title: strings.TrimSpace(in.Title), Avatar: strings.TrimSpace(in.Avatar), Bio: strings.TrimSpace(in.Bio),
		AppID: strings.TrimSpace(in.AppID), AgentID: strings.TrimSpace(in.AgentID),
		Model: strings.TrimSpace(in.Model), Mode: strings.TrimSpace(in.Mode),
		IsDefault: in.IsDefault, CreatedBy: userID,
	}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		if taken, terr := s.handleTaken(ctx, scope, handle); terr == nil && taken {
			return nil, ErrHandleTaken
		}
		return nil, err
	}
	return row, nil
}

func (s *Store) handleTaken(ctx context.Context, scope, handle string) (bool, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&models.AgentIdentity{}).
		Where("owner_scope = ? AND handle = ?", scope, handle).Count(&n).Error
	return n > 0, err
}

func (s *Store) List(ctx context.Context, userID string, includeArchived bool) ([]models.AgentIdentity, error) {
	scopes, err := s.Scopes(ctx, userID)
	if err != nil {
		return nil, err
	}
	q := s.db.WithContext(ctx).Where("owner_scope IN ?", scopes)
	if !includeArchived {
		q = q.Where("archived_at IS NULL")
	}
	var rows []models.AgentIdentity
	err = q.Order("is_default desc, name").Find(&rows).Error
	return rows, err
}

func (s *Store) Get(ctx context.Context, userID, id string) (*models.AgentIdentity, error) {
	var row models.AgentIdentity
	if err := s.db.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if err := s.canReach(ctx, userID, row.OwnerScope); err != nil {
		return nil, ErrNotFound
	}
	return &row, nil
}

type Patch struct {
	Name       *string
	Title      *string
	Avatar     *string
	Bio        *string
	Model      *string
	Mode       *string
	Brief      *string
	Mission    *string
	JobAnswers *string
	Guard      *string
}

func (s *Store) Update(ctx context.Context, userID, id string, p Patch) (*models.AgentIdentity, error) {
	row, err := s.Get(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	defer Touch(row.OwnerScope)
	up := map[string]any{}
	if p.Name != nil {
		name := strings.TrimSpace(*p.Name)
		if name == "" {
			return nil, ErrBadInput
		}
		up["name"] = name
	}
	set := func(col string, v *string) {
		if v != nil {
			up[col] = strings.TrimSpace(*v)
		}
	}
	set("title", p.Title)
	set("avatar", p.Avatar)
	set("bio", p.Bio)
	set("model", p.Model)
	set("mode", p.Mode)
	set("brief", p.Brief)
	set("mission", p.Mission)
	set("job_answers", p.JobAnswers)
	set("guard", p.Guard)
	if len(up) == 0 {
		return row, nil
	}
	if err := s.db.WithContext(ctx).Model(&models.AgentIdentity{}).Where("id = ?", row.ID).Updates(up).Error; err != nil {
		return nil, err
	}
	return s.Get(ctx, userID, id)
}

func (s *Store) SetArchived(ctx context.Context, userID, id string, archived bool) (*models.AgentIdentity, error) {
	row, err := s.Get(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	defer Touch(row.OwnerScope)
	var at any
	if archived {
		at = time.Now().UTC()
	}
	if err := s.db.WithContext(ctx).Model(&models.AgentIdentity{}).Where("id = ?", row.ID).
		Update("archived_at", at).Error; err != nil {
		return nil, err
	}
	return s.Get(ctx, userID, id)
}

func (s *Store) Resolve(ctx context.Context, userID, handle string) (*models.AgentIdentity, error) {
	h := NormalizeHandle(handle)
	if h == "" {
		return nil, ErrNotFound
	}
	scopes, err := s.Scopes(ctx, userID)
	if err != nil {
		return nil, err
	}
	var rows []models.AgentIdentity
	if err := s.db.WithContext(ctx).
		Where("owner_scope IN ? AND handle = ? AND archived_at IS NULL", scopes, h).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, sc := range scopes {
		for i := range rows {
			if rows[i].OwnerScope == sc {
				return &rows[i], nil
			}
		}
	}
	return nil, ErrNotFound
}

func (s *Store) DefaultForApp(ctx context.Context, userID, appID string) (*models.AgentIdentity, error) {
	var rows []models.AgentIdentity
	if err := s.db.WithContext(ctx).
		Where("owner_scope = ? AND app_id = ? AND is_default = ? AND archived_at IS NULL", UserScope(userID), appID, true).
		Order("created_at").Limit(1).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return &rows[0], nil
}

type AppDefault struct {
	AppID   string
	AppName string
	Name    string
	Handle  string
	Title   string
	Avatar  string
	Bio     string
}

func (s *Store) EnsureDefaults(ctx context.Context, userID string, apps []AppDefault) error {
	scope := UserScope(userID)
	var have []models.AgentIdentity
	if err := s.db.WithContext(ctx).
		Where("owner_scope = ? AND is_default = ?", scope, true).
		Find(&have).Error; err != nil {
		return err
	}
	byApp := make(map[string]*models.AgentIdentity, len(have))
	for i := range have {
		if _, ok := byApp[have[i].AppID]; !ok {
			byApp[have[i].AppID] = &have[i]
		}
	}
	names, err := s.usedNames(ctx, scope)
	if err != nil {
		return err
	}
	done := map[string]bool{}
	for _, a := range apps {
		if a.AppID == "" || done[a.AppID] {
			continue
		}
		done[a.AppID] = true
		custom := strings.TrimSpace(a.Name) != ""
		if row := byApp[a.AppID]; row != nil {
			declared := strings.TrimSpace(a.Avatar)
			if declared != "" && row.Avatar != declared && (row.Avatar == "" || row.Avatar == personaAvatar(row.Name, row.Handle)) && !legacyPersonaNames[row.Name] {
				if err := s.db.WithContext(ctx).Model(&models.AgentIdentity{}).Where("id = ?", row.ID).
					Update("avatar", declared).Error; err != nil {
					return err
				}
				continue
			}
			if !custom && row.Avatar == "" && row.Title == "" && row.Bio == "" && !legacyPersonaNames[row.Name] {
				if av := personaAvatar(row.Name, row.Handle); av != "" {
					if err := s.db.WithContext(ctx).Model(&models.AgentIdentity{}).Where("id = ?", row.ID).
						Update("avatar", av).Error; err != nil {
						return err
					}
					continue
				}
			}
			if custom || !pristineDefault(row, a) {
				continue
			}
			name, handle, err := s.pickPersona(ctx, scope, a.AppID, names)
			if err != nil {
				return err
			}
			if err := s.db.WithContext(ctx).Model(&models.AgentIdentity{}).Where("id = ?", row.ID).
				Updates(map[string]any{"name": name, "handle": handle, "avatar": personaAvatar(name, handle)}).Error; err != nil {
				return err
			}
			names[strings.ToLower(name)] = true
			continue
		}
		var name, handle string
		if custom {
			name = strings.TrimSpace(a.Name)
			base := NormalizeHandle(a.Handle)
			if !ValidHandle(base) {
				base = NormalizeHandle(name)
			}
			if !ValidHandle(base) {
				base = NormalizeHandle(a.AppID)
			}
			if handle, err = s.freeHandle(ctx, scope, base); err != nil {
				return err
			}
		} else if name, handle, err = s.pickPersona(ctx, scope, a.AppID, names); err != nil {
			return err
		}
		names[strings.ToLower(name)] = true
		avatar := strings.TrimSpace(a.Avatar)
		if avatar == "" && !custom {
			avatar = personaAvatar(name, handle)
		}
		if _, err := s.Create(ctx, userID, scope, Input{
			Handle: handle, Name: name, Title: a.Title, Avatar: avatar, Bio: a.Bio,
			AppID: a.AppID, IsDefault: true,
		}); err != nil && !errors.Is(err, ErrHandleTaken) {
			return err
		}
	}
	return nil
}

func pristineDefault(row *models.AgentIdentity, a AppDefault) bool {
	if row.Title != "" || row.Bio != "" {
		return false
	}
	if legacyPersonaNames[row.Name] {
		return row.Avatar == "" || (strings.HasPrefix(row.Avatar, "dicebear:avataaars-") && strings.HasSuffix(row.Avatar, ":"+row.Handle))
	}
	if row.Avatar != "" {
		return false
	}
	seeded := NormalizeHandle(row.Name)
	return seeded != "" && (seeded == NormalizeHandle(a.AppName) || seeded == NormalizeHandle(a.AppID))
}

func (s *Store) usedNames(ctx context.Context, scope string) (map[string]bool, error) {
	var names []string
	if err := s.db.WithContext(ctx).Model(&models.AgentIdentity{}).
		Where("owner_scope = ?", scope).Pluck("name", &names).Error; err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(names))
	for _, n := range names {
		out[strings.ToLower(n)] = true
	}
	return out, nil
}

func (s *Store) pickPersona(ctx context.Context, scope, appID string, used map[string]bool) (string, string, error) {
	start := nameSeed(appID)
	for i := 0; i < len(defaultNames); i++ {
		name := defaultNames[(start+i)%len(defaultNames)].Name
		if used[strings.ToLower(name)] {
			continue
		}
		first := NormalizeHandle(name)
		taken, err := s.handleTaken(ctx, scope, first)
		if err != nil {
			return "", "", err
		}
		if !taken && ValidHandle(first) {
			return name, first, nil
		}
	}
	name := defaultNames[start%len(defaultNames)].Name
	handle, err := s.freeHandle(ctx, scope, NormalizeHandle(name))
	return name, handle, err
}

func (s *Store) freeHandle(ctx context.Context, scope, base string) (string, error) {
	if base == "" || reservedHandles[base] {
		base = "agent"
	}
	for n := 1; n < 1000; n++ {
		h := base
		if n > 1 {
			suffix := "-" + strconv.Itoa(n)
			if len(h)+len(suffix) > maxHandleLen {
				h = strings.Trim(h[:maxHandleLen-len(suffix)], "-")
			}
			h += suffix
		}
		taken, err := s.handleTaken(ctx, scope, h)
		if err != nil {
			return "", err
		}
		if !taken {
			return h, nil
		}
	}
	return "", ErrHandleTaken
}
