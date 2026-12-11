package middleware

import (
	"net/http"
	"strings"

	"github.com/tidert/tidert/gateway/internal/background"
	"github.com/tidert/tidert/gateway/internal/db"
)

// NotifyOnWrite wraps mutating admin handlers and emits a Postgres NOTIFY
// on success so peer instances reload their caches without waiting for
// the 30 s periodic refresh.
//
// The NOTIFY payload encodes the resource kind derived from the path
// (provider / credential / model / route / plan / settings / overage).
//
// Inline single-instance reloads already happen in the handler bodies;
// this middleware is purely the cross-instance fan-out.
func NotifyOnWrite(pool *db.Pool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if pool == nil || !isMutation(r.Method) {
				next.ServeHTTP(w, r)
				return
			}
			sr := &statusRecorder{ResponseWriter: w}
			next.ServeHTTP(sr, r)
			if sr.status < 200 || sr.status >= 300 {
				return
			}
			ch, payload := classifyMutation(r.URL.Path)
			if ch == "" {
				return
			}
			background.Notify(r.Context(), pool, ch, payload)
		})
	}
}

func isMutation(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// classifyMutation maps a mutation URL to the right NOTIFY channel +
// payload. Payload is "kind:key" so peer instances can invalidate just
// the affected row (per-user plan, per-credential, etc.) instead of
// wiping the whole cache on every admin tweak.
//
// Examples:
//
//	PUT /admin/quota/users/42       → "user_plan:42"
//	PATCH /admin/credentials/abcd-… → "credential:abcd-…"
//	POST /admin/quota/plans         → "plan:" (no specific id; full reload)
//
// When no id is present after the kind, listeners fall back to a
// broad invalidation (acceptable for one-off admin actions, never on
// hot path).
//
// Mirrors the Python gateway's payload contract so mixed-language
// deployments share the invalidation stream.
func classifyMutation(path string) (channel string, payload string) {
	switch {
	case strings.HasPrefix(path, "/admin/providers"):
		return background.ChannelConfigCache, "provider:" + segmentAfter(path, "/admin/providers")
	case strings.HasPrefix(path, "/admin/credentials"):
		return background.ChannelConfigCache, "credential:" + segmentAfter(path, "/admin/credentials")
	case strings.HasPrefix(path, "/admin/models"):
		return background.ChannelConfigCache, "model:" + segmentAfter(path, "/admin/models")
	case strings.HasPrefix(path, "/admin/routes"):
		return background.ChannelConfigCache, "route:" + segmentAfter(path, "/admin/routes")
	case strings.HasPrefix(path, "/admin/quota/plans"):
		return background.ChannelConfigCache, "plan:" + segmentAfter(path, "/admin/quota/plans")
	case strings.HasPrefix(path, "/admin/quota/users"):
		return background.ChannelConfigCache, "user_plan:" + segmentAfter(path, "/admin/quota/users")
	case strings.HasPrefix(path, "/admin/credential-categories"):
		return background.ChannelConfigCache, "category:" + segmentAfter(path, "/admin/credential-categories")
	case strings.HasPrefix(path, "/admin/settings/runtime"):
		return background.ChannelRuntimeSettings, "runtime_settings:"
	}
	return "", ""
}

// segmentAfter returns the FIRST path segment after a given prefix,
// stripping any sub-resource (e.g. "/admin/credentials/abcd/rotate"
// returns "abcd"). Returns "" when nothing meaningful follows the
// prefix (POST /admin/credentials → ""), in which case the receiving
// listener does a broad invalidation.
func segmentAfter(path, prefix string) string {
	rest := strings.TrimPrefix(path, prefix)
	rest = strings.TrimPrefix(rest, "/")
	if rest == "" {
		return ""
	}
	if i := strings.Index(rest, "/"); i != -1 {
		return rest[:i]
	}
	return rest
}
