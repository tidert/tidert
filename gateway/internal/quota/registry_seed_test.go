package quota

import "time"

// seedUser puts a resolved plan in the registry's cache, as if it had been read.
func seedUser(r *Registry, userID, planID string, def *Definition) {
	e := &userEntry{hasRow: true, planID: planID, fetched: time.Now(), gen: r.gen,
		rec: userPlanRecord{UserID: userID, PlanID: planID, Effective: def, CachedAt: time.Now()}}
	e.lastUsed.Store(time.Now().UnixNano())
	r.users[userID] = e
}
