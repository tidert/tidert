package quota

import (
	"context"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/fluxrt/fluxrt/gateway/internal/db"
)

// Project identities ("proj_<id>") bill the end users of a published project.
// In live mode they never consult a plan: a funded balance serves the request
// (debited by its real cost), an empty one blocks it. In test mode the
// project runs on its creator's own plan and wallet, exactly as if the
// creator made the calls. Audio and realtime are refused for projects until
// those paths can bill them.
func IsProjectIdentity(userID string) bool { return db.IsProjectAccount(userID) }

type projectInfo struct {
	owner string
	live  bool
}

func projectBlock(userID, reason string) *BlockInfo {
	return &BlockInfo{
		UserID:       userID,
		BlockedUntil: time.Now().UTC().Add(time.Minute),
		Reason:       reason,
		Metric:       "prepaid_usd",
		Window:       "balance",
	}
}

// SetProject records a project's owner and mode (on open and on a mode switch).
func (e *Engine) SetProject(id, owner, mode string) {
	if !IsProjectIdentity(id) || owner == "" {
		return
	}
	e.mu.Lock()
	e.projects[id] = projectInfo{owner: owner, live: mode == db.ProjectModeLive}
	e.mu.Unlock()
}

func (e *Engine) refreshProjects(ctx context.Context) {
	if e.pool == nil {
		return
	}
	list, err := e.pool.LoadProjectAccounts(ctx)
	if err != nil {
		log.Warn().Err(err).Msg("project accounts not loaded")
		return
	}
	m := make(map[string]projectInfo, len(list))
	for _, a := range list {
		m[a.ID] = projectInfo{owner: a.OwnerUserID, live: a.Mode == db.ProjectModeLive}
	}
	e.mu.Lock()
	e.projects = m
	e.mu.Unlock()
}

// testProjectOwner returns the creator of a project running in test mode. An
// unknown project is never in test mode: it falls back to its own balance.
func (e *Engine) testProjectOwner(id string) (string, bool) {
	if !IsProjectIdentity(id) {
		return "", false
	}
	e.mu.RLock()
	p, ok := e.projects[id]
	e.mu.RUnlock()
	if !ok || p.live || p.owner == "" || IsProjectIdentity(p.owner) {
		return "", false
	}
	return p.owner, true
}

// BillingIdentity is the identity whose plan counters and wallet a request
// of userID is charged on: the creator for a project in test mode, userID
// itself otherwise.
func (e *Engine) BillingIdentity(userID string) string {
	if owner, ok := e.testProjectOwner(userID); ok {
		return owner
	}
	return userID
}
