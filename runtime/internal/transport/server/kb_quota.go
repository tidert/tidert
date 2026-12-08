package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

// kbQuota caps a workspace's knowledge-base storage. -1 means unlimited. Sizes
// are in bytes. This is the ONE place to tune the numbers — keep the keys in
// sync with the pricing tiers (free/starter/plus/pro/max, see the web tiers.ts).
type kbQuota struct {
	MaxDocBytes     int64 `json:"max_doc_bytes"`     // largest single indexed document
	MaxTotalBytes   int64 `json:"max_total_bytes"`   // total indexed across the workspace
	MaxDocs         int64 `json:"max_docs"`          // total documents
	MaxKBs          int64 `json:"max_kbs"`           // number of knowledge bases
	MaxWebsitePages int64 `json:"max_website_pages"` // pages one website crawl may index
}

const mib = 1 << 20
const gib = 1 << 30

var kbQuotaUnlimited = kbQuota{MaxDocBytes: -1, MaxTotalBytes: -1, MaxDocs: -1, MaxKBs: -1, MaxWebsitePages: -1}

func (d *Daemon) planContext(r *http.Request) (plan string, unlimited bool) {
	if d.cfg == nil || !d.cfg.Auth.Enabled {
		return "self-host", true
	}
	if len(d.cfg.Quotas.Plans) == 0 {
		return "unlimited", true
	}
	c := ClaimsOf(r.Context())
	if c != nil {
		for _, role := range c.Roles {
			if strings.EqualFold(role, "admin") {
				return "admin", true
			}
		}
		for _, p := range c.Permissions {
			if p == "*" {
				return "admin", true
			}
		}
	}
	return d.quotaPlanName(planTierFromClaims(c)), false
}

func (d *Daemon) quotaPlanName(plan string) string {
	p := strings.ToLower(strings.TrimSpace(plan))
	if d.cfg == nil {
		return p
	}
	if _, ok := d.cfg.Quotas.Plans[p]; ok {
		return p
	}
	return strings.ToLower(strings.TrimSpace(d.cfg.Quotas.DefaultPlan))
}

func (d *Daemon) quotaPlan(plan string) (config.QuotaPlan, bool) {
	if d.cfg == nil {
		return config.QuotaPlan{}, false
	}
	q, ok := d.cfg.Quotas.Plans[plan]
	return q, ok
}

func kbQuotaOf(q config.QuotaPlan) kbQuota {
	return kbQuota{MaxDocBytes: q.KnowledgeMaxDocBytes, MaxTotalBytes: q.KnowledgeMaxTotalBytes, MaxDocs: q.KnowledgeMaxDocs, MaxKBs: q.KnowledgeMaxBases, MaxWebsitePages: q.KnowledgeMaxWebsitePages}
}

func (d *Daemon) kbQuotaFor(r *http.Request) (plan string, q kbQuota) {
	plan, unlimited := d.planContext(r)
	if unlimited {
		return plan, kbQuotaUnlimited
	}
	if p, ok := d.quotaPlan(plan); ok {
		return plan, kbQuotaOf(p)
	}
	return plan, kbQuotaUnlimited
}

func (d *Daemon) kbQuotaForPlan(plan string) kbQuota {
	switch plan {
	case "self-host", "admin", "unlimited":
		return kbQuotaUnlimited
	}
	if p, ok := d.quotaPlan(d.quotaPlanName(plan)); ok {
		return kbQuotaOf(p)
	}
	return kbQuotaUnlimited
}

func planTierFromClaims(c *VerifierClaims) string {
	if c == nil {
		return ""
	}
	if t := claimString(c.Raw, "plan_tier"); t != "" {
		return strings.ToLower(t)
	}
	if t := claimString(c.Raw, "plan"); t != "" {
		return strings.ToLower(t)
	}
	return ""
}

// overQuota reports whether adding one document of newBytes to the current
// usage would breach the quota, with a user-facing reason. A zero limit is
// treated as unlimited defensively; -1 is explicitly unlimited.
func (q kbQuota) overDoc(usedBytes, usedDocs, newBytes int64) string {
	if q.MaxDocBytes > 0 && newBytes > q.MaxDocBytes {
		return "This document is larger than allowed (" + humanBytes(q.MaxDocBytes) + " per document)."
	}
	if q.MaxTotalBytes > 0 && usedBytes+newBytes > q.MaxTotalBytes {
		return "Indexing this document would exceed the total knowledge size allowed (" + humanBytes(q.MaxTotalBytes) + "). Remove documents to make room."
	}
	if q.MaxDocs > 0 && usedDocs+1 > q.MaxDocs {
		return "The document limit is reached. Remove documents to make room."
	}
	return ""
}

func (q kbQuota) overKB(usedKBs int64) string {
	if q.MaxKBs > 0 && usedKBs+1 > q.MaxKBs {
		return "The knowledge base limit is reached."
	}
	return ""
}

func humanBytes(n int64) string {
	switch {
	case n >= gib:
		return strconv.FormatFloat(float64(n)/gib, 'f', -1, 64) + " GB"
	case n >= mib:
		return strconv.FormatFloat(float64(n)/mib, 'f', -1, 64) + " MB"
	default:
		return strconv.FormatFloat(float64(n)/1024, 'f', -1, 64) + " KB"
	}
}

// GET /api/kb/usage — current usage, plan, and limits for the caller's
// workspace, so a client can show what's left in real time.
func (d *Daemon) kbUsage(w http.ResponseWriter, r *http.Request) {
	userID, store, ok := d.kbCaller(w, r)
	if !ok {
		return
	}
	bytes, docs, kbs, err := store.Usage(r.Context(), userID)
	if err != nil {
		writeKBErr(w, err)
		return
	}
	plan, q := d.kbQuotaFor(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"plan": plan,
		"usage": map[string]any{
			"bytes": bytes,
			"docs":  docs,
			"kbs":   kbs,
		},
		"limits": q,
	})
}

func claimString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}
