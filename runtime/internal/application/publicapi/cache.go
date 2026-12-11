package publicapi

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"gorm.io/gorm"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

// Versions tells whether a table changed, on this node or, through the
// database's change notifications, on another one. Version moves on every write;
// Rows only when a row already there may have changed (not on an insert). The
// daemon plugs the database's versions in at start; without them every lookup
// reads the database.
type Versions interface {
	Version(table string) uint64
	Rows(table string) uint64
	Trusted(db *gorm.DB) bool
}

var versions atomic.Pointer[Versions]

// UseVersions makes the lookups of a request (keys, projects, end users, plans)
// answer from memory while their table has not changed.
func UseVersions(v Versions) {
	if v == nil {
		versions.Store(nil)
		return
	}
	versions.Store(&v)
}

const (
	tableKeys     = "public_project_keys"
	tableProjects = "public_projects"
	tableEndUsers = "public_end_users"
	tablePlans    = "public_plans"

	// cacheCap bounds one table's entries for one database; past it the table
	// starts over empty rather than growing without end.
	cacheCap = 100_000
)

type cached[T any] struct {
	version uint64
	value   T
}

type table[T any] struct {
	mu      sync.RWMutex
	entries map[string]cached[T]
}

func (t *table[T]) get(key string, version uint64) (T, bool) {
	t.mu.RLock()
	e, ok := t.entries[key]
	t.mu.RUnlock()
	if !ok || e.version != version {
		var zero T
		return zero, false
	}
	return e.value, true
}

func (t *table[T]) put(key string, version uint64, value T) {
	t.mu.Lock()
	if t.entries == nil || len(t.entries) >= cacheCap {
		t.entries = map[string]cached[T]{}
	}
	t.entries[key] = cached[T]{version: version, value: value}
	t.mu.Unlock()
}

type keyEntry struct {
	projectID string
	kind      string
}

// CachedTables are the tables whose changes, on any node, must reach this one.
func CachedTables() []string {
	return []string{tableKeys, tableProjects, tableEndUsers, tablePlans}
}

// lookups is the memory of one database: tests open many in one process.
type lookups struct {
	keys          table[keyEntry]
	projects      table[models.PublicProject]
	endUsers      table[models.PublicEndUser]
	endUsersByExt table[string]
	plans         table[[]Plan]
}

var lookupsByDB sync.Map // *gorm.Config -> *lookups

// remember says whether lookups of db may be answered from memory and, if so,
// returns its memory and the current version of table. The version is read
// before the database is: a write during the read moves it, and the entry the
// read stores is then never served.
// Row lookups (a key, a project, an end user) only cache rows found, so they
// follow Rows; a list (a project's plans) follows Version, which inserts move.
func remember(db *gorm.DB, name string) (*lookups, uint64, bool) {
	return rememberBy(db, name, true)
}

func rememberList(db *gorm.DB, name string) (*lookups, uint64, bool) {
	return rememberBy(db, name, false)
}

func rememberBy(db *gorm.DB, name string, rows bool) (*lookups, uint64, bool) {
	vp := versions.Load()
	if vp == nil || db == nil || db.Config == nil {
		return nil, 0, false
	}
	v := *vp
	if !v.Trusted(db) {
		return nil, 0, false
	}
	l, _ := lookupsByDB.LoadOrStore(db.Config, &lookups{})
	if rows {
		return l.(*lookups), v.Rows(name), true
	}
	return l.(*lookups), v.Version(name), true
}

func endUserExtKey(projectID, externalID string) string {
	return projectID + "\x00" + externalID
}

func clonePlans(in []Plan) []Plan {
	out := make([]Plan, len(in))
	copy(out, in)
	return out
}

// projectRow reads one project, from memory while public_projects is unchanged.
func (s *Store) projectRow(ctx context.Context, id string) (*models.PublicProject, error) {
	l, version, ok := remember(s.db, tableProjects)
	if ok {
		if p, hit := l.projects.get(id, version); hit {
			return &p, nil
		}
	}
	var p models.PublicProject
	if err := s.db.WithContext(ctx).First(&p, "id = ?", id).Error; err != nil {
		return nil, err
	}
	if ok {
		l.projects.put(id, version, p)
	}
	return &p, nil
}

// endUserRow reads one end user by id, in any state, from memory while
// public_end_users is unchanged.
func (s *Store) endUserRow(ctx context.Context, id string) (*models.PublicEndUser, error) {
	l, version, ok := remember(s.db, tableEndUsers)
	if ok {
		if u, hit := l.endUsers.get(id, version); hit {
			return &u, nil
		}
	}
	var u models.PublicEndUser
	if err := s.db.WithContext(ctx).First(&u, "id = ?", id).Error; err != nil {
		return nil, err
	}
	if ok {
		l.endUsers.put(id, version, u)
	}
	return &u, nil
}

// EndUserRecord reads one end user by id, in any state (system use, e.g. the
// profile an app sees of its user).
func (s *Store) EndUserRecord(ctx context.Context, id string) (*models.PublicEndUser, error) {
	u, err := s.endUserRow(ctx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return u, err
}
