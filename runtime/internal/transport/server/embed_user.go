package server

import (
	"context"
	"log/slog"
	"net/http"
	pathpkg "path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tidert/tidert/runtime/internal/infrastructure/connector"
	"github.com/tidert/tidert/runtime/internal/transport/apihttp"
)

func init() { connector.AccountsFor = connectorAccounts }

const embedUserPrefix = "eu_"

type embedUser struct {
	User       string
	Owner      string
	App        string
	Key        string
	Connectors string
	// Project and Apps are set for an end user of a published project, which may
	// reach several of the creator's agents instead of a single embedded one.
	Project string
	Apps    []string
}

func embedUserFromClaims(c *VerifierClaims) *embedUser {
	if c == nil || c.Raw == nil {
		return nil
	}
	if use, _ := c.Raw["token_use"].(string); use != "embed_user" {
		return nil
	}
	str := func(k string) string {
		v, _ := c.Raw[k].(string)
		return strings.TrimSpace(v)
	}
	e := &embedUser{User: c.UserID, Owner: str("owner"), App: str("app"), Key: str("embed_key"), Connectors: str("connectors"),
		Project: str("project"), Apps: claimStrings(c.Raw["apps"])}
	if !strings.HasPrefix(e.User, embedUserPrefix) || e.Owner == "" || (e.App == "" && len(e.Apps) == 0) || e.Owner == e.User {
		return &embedUser{User: c.UserID}
	}
	// The creator's own accounts only when the creator chose them.
	if e.Connectors != "owner" {
		e.Connectors = "visitor"
	}
	return e
}

func embedUserOf(ctx context.Context) *embedUser {
	return embedUserFromClaims(ClaimsOf(ctx))
}

func (e *embedUser) valid() bool {
	return e != nil && e.Owner != "" && (e.App != "" || len(e.Apps) > 0)
}

// allows reports whether the visitor may reach appID.
func (e *embedUser) allows(appID string) bool {
	if e == nil || appID == "" {
		return false
	}
	if appID == e.App {
		return true
	}
	for _, a := range e.Apps {
		if a == appID {
			return true
		}
	}
	return false
}

func claimStrings(v any) []string {
	var out []string
	switch xs := v.(type) {
	case []string:
		out = append(out, xs...)
	case []any:
		for _, x := range xs {
			if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
	}
	return out
}

var embedPrincipals sync.Map

type rememberedEmbedUser struct {
	user embedUser
	seen time.Time
}

const embedPrincipalTTL = 48 * time.Hour

var embedPrincipalsPruned atomic.Int64

func rememberEmbedUser(e *embedUser) {
	if !e.valid() {
		return
	}
	now := time.Now()
	embedPrincipals.Store(e.User, rememberedEmbedUser{user: *e, seen: now})
	last := embedPrincipalsPruned.Load()
	if now.UnixNano()-last > int64(10*time.Minute) && embedPrincipalsPruned.CompareAndSwap(last, now.UnixNano()) {
		embedPrincipals.Range(func(k, v any) bool {
			if now.Sub(v.(rememberedEmbedUser).seen) > embedPrincipalTTL {
				embedPrincipals.Delete(k)
			}
			return true
		})
	}
}

func embedUserByID(userID string) (embedUser, bool) {
	if !strings.HasPrefix(userID, embedUserPrefix) {
		return embedUser{}, false
	}
	v, ok := embedPrincipals.Load(userID)
	if !ok {
		return embedUser{}, false
	}
	r := v.(rememberedEmbedUser)
	if time.Since(r.seen) > embedPrincipalTTL {
		embedPrincipals.Delete(userID)
		return embedUser{}, false
	}
	return r.user, true
}

func connectorAccounts(userID string) (associateAs, connectAs string) {
	e, ok := embedUserByID(userID)
	if !ok {
		return userID, userID
	}
	if e.Connectors == "visitor" {
		return e.Owner, e.User
	}
	return e.Owner, e.Owner
}

var embedReadable = map[string]bool{
	"manifest": true, "skills": true, "templates": true, "icon": true, "ui-config": true,
	"widgets": true, "snippets": true, "status": true, "approvals": true, "notifications": true,
	"assets": true, "artifacts": true, "blobs": true, "docs": true, "model-defaults": true,
}

// What a visitor may do inside one of its own conversations: the chat and its
// own workspace, nothing that administers the app or reaches infrastructure.
// Closed by default: a route added later stays out until it is listed here.
// "*" is one path segment, "**" one or more.
var embedSessionRoutes = []struct {
	methods string
	pattern string
}{
	{"GET PATCH DELETE", ""},
	{"GET", "history"}, {"GET", "events"}, {"GET", "state"}, {"GET", "snapshot"},
	{"POST", "messages"}, {"POST", "abort"}, {"POST", "compact"},
	{"GET", "model"}, {"GET", "memory"}, {"GET", "export"}, {"POST", "fork"},
	{"GET", "agents"}, {"POST", "agents/*/cancel"},
	{"GET", "queue"}, {"POST", "queue/clear"}, {"DELETE", "queue/*"},
	{"GET", "tasks"}, {"POST", "tasks/*/cancel"},
	{"GET POST", "feedback"}, {"GET POST", "pins"}, {"GET POST", "reactions"},
	{"GET", "voice/audio"}, {"POST", "voice/room"},
	{"GET", "preview"}, {"GET", "preview/token"}, {"GET", "preview/serve/**"}, {"GET", "images/*"},
	// The visitor's own page, driven by the agent (embedded chat).
	{"POST", "page/attach"}, {"POST", "page/detach"}, {"POST", "page/response"},
	{"GET", "workspace"}, {"GET", "workspace/tree"}, {"GET", "workspace/search"}, {"GET", "workspace/find"},
	{"GET", "workspace/changes"}, {"GET", "workspace/diff"}, {"GET", "workspace/history"},
	{"GET", "workspace/trash"}, {"POST", "workspace/trash/restore"},
	{"GET PUT DELETE", "workspace/files/**"},
	{"POST", "workspace/files/approve"}, {"POST", "workspace/files/approve-all"}, {"POST", "workspace/files/approve-hunks"},
	{"POST", "workspace/files/reject"}, {"POST", "workspace/files/reject-hunks"}, {"POST", "workspace/files/**"},
	{"POST", "workspace/revert"}, {"POST", "workspace/fileop"}, {"POST", "workspace/upload/**"},
	{"GET", "workspace/download/**"}, {"GET", "workspace/export"},
}

func embedRouteMatch(pattern string, parts []string) bool {
	if pattern == "" {
		return len(parts) == 0
	}
	pat := strings.Split(pattern, "/")
	for i, p := range pat {
		if p == "**" {
			return len(parts) > i
		}
		if i >= len(parts) || (p != "*" && p != parts[i]) || parts[i] == "" {
			return false
		}
	}
	return len(parts) == len(pat)
}

func embedSessionPathAllowed(method, rest string) bool {
	if rest == "search" {
		return method == http.MethodGet
	}
	parts := strings.Split(rest, "/")
	if parts[0] == "" {
		return false
	}
	sub := parts[1:]
	for _, r := range embedSessionRoutes {
		if strings.Contains(" "+r.methods+" ", " "+method+" ") && embedRouteMatch(r.pattern, sub) {
			if r.pattern == "workspace/files/**" && method == http.MethodPost {
				// Only a file's own revert; the other POSTs are listed above.
				return sub[len(sub)-1] == "revert"
			}
			return true
		}
	}
	return false
}

func embedPathAllowed(e *embedUser, method, path string) bool {
	if path != pathpkg.Clean(path) || strings.Contains(path, "..") {
		return false
	}
	target := e.App
	if rest, ok := strings.CutPrefix(path, "/api/apps/"); ok {
		first, _, _ := strings.Cut(rest, "/")
		if !e.allows(first) {
			return false
		}
		target = first
	}
	app := "/api/apps/" + target
	switch {
	case path == app:
		return method == http.MethodGet
	case path == app+"/sessions":
		return method == http.MethodGet || method == http.MethodPost
	case strings.HasPrefix(path, app+"/sessions/"):
		return embedSessionPathAllowed(method, strings.TrimPrefix(path, app+"/sessions/"))
	case path == app+"/blobs", path == app+"/approve":
		return method == http.MethodPost
	case path == app+"/functions/access":
		return method == http.MethodGet
	case strings.HasPrefix(path, app+"/functions/") && strings.HasSuffix(path, "/call"):
		name := strings.TrimSuffix(strings.TrimPrefix(path, app+"/functions/"), "/call")
		return method == http.MethodPost && name != "" && !strings.Contains(name, "/")
	case path == "/api/apps":
		return method == http.MethodGet
	case method == http.MethodGet && strings.HasPrefix(path, app+"/"):
		first, _, _ := strings.Cut(strings.TrimPrefix(path, app+"/"), "/")
		return embedReadable[first]
	case path == "/api/connectors":
		return method == http.MethodGet // answered empty unless the project uses visitors' accounts
	case path == "/api/connectors/connect":
		return method == http.MethodGet && e.Connectors == "visitor"
	case path == "/api/connectors/disconnect", path == "/api/connectors/connect-key":
		return method == http.MethodPost && e.Connectors == "visitor"
	}
	return false
}

func embedUserGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e := embedUserOf(r.Context())
		if e == nil {
			next.ServeHTTP(w, r)
			return
		}
		if !e.valid() || !embedPathAllowed(e, r.Method, r.URL.Path) {
			slog.Warn("embed: a visitor token was refused outside its agent", "user", e.User, "app", e.App, "method", r.Method, "path", r.URL.Path)
			writeError(w, http.StatusForbidden, "embed_scope", "this embedded agent cannot do that")
			return
		}
		rememberEmbedUser(e)
		next.ServeHTTP(apihttp.VisitorWriter{ResponseWriter: w}, r)
	})
}

func servesVisitor(w http.ResponseWriter) bool { return apihttp.ServesVisitor(w) }

func withoutServerPaths(body any) any { return apihttp.WithoutServerPaths(body) }
