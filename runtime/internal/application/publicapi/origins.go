package publicapi

import (
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

const originCacheMax = 2048

type originEntry struct {
	ok bool
	at time.Time
}

// NewOriginChecker reports whether a browser origin belongs to an enabled
// published project. Results (negative ones too) are cached for ttl in a
// bounded map, so random origins neither hammer the database nor grow memory.
func NewOriginChecker(db *gorm.DB, ttl time.Duration) func(origin string) bool {
	var mu sync.Mutex
	cache := map[string]originEntry{}
	return func(origin string) bool {
		n, err := NormalizeOrigin(origin)
		if err != nil {
			return false
		}
		now := time.Now()
		mu.Lock()
		if e, hit := cache[n]; hit && now.Sub(e.at) < ttl {
			mu.Unlock()
			return e.ok
		}
		mu.Unlock()

		ok := false
		var rows []models.PublicProject
		// LIKE only narrows the rows (its wildcards can over-match); the exact
		// check below decides.
		if err := db.Where("enabled = ? AND origins LIKE ?", true, `%"`+n+`"%`).Find(&rows).Error; err == nil {
			for i := range rows {
				if AllowsOrigin(&rows[i], n) {
					ok = true
					break
				}
			}
		}

		mu.Lock()
		if len(cache) >= originCacheMax {
			cache = map[string]originEntry{}
		}
		cache[n] = originEntry{ok: ok, at: now}
		mu.Unlock()
		return ok
	}
}
