package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/publicapi"
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/transport/apihttp"
)

const appendWaitBudget = 2 * time.Second

func appendCtx(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, appendWaitBudget)
}

func appendErrStatus(err error) int {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return http.StatusServiceUnavailable
	}
	if errors.Is(err, sessionstore.ErrQueueFull) {
		return http.StatusTooManyRequests
	}
	if errors.Is(err, sessionstore.ErrBusStopped) || errors.Is(err, sessionstore.ErrFlusherStop) {
		return http.StatusServiceUnavailable
	}
	return http.StatusInternalServerError
}

type userKey struct{}

func withUserID(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, userKey{}, userID)
}

func userIDOf(ctx context.Context) string {
	v, _ := ctx.Value(userKey{}).(string)
	return v
}

func authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if userIDOf(r.Context()) != "" {
			next.ServeHTTP(w, r)
			return
		}
		uid := strings.TrimSpace(r.Header.Get("X-User-ID"))
		if uid == "" {
			uid = "anonymous"
		}
		r = r.WithContext(withUserID(r.Context(), uid))
		next.ServeHTTP(w, r)
	})
}

// apiKeyExchangeFunc trades a raw "dk_..." API key for the identity it
// represents - see exchangeAPIKey. Injected rather than called directly so
// existing tests can keep exercising jwtAuthMiddleware with a bare verifier.
type apiKeyExchangeFunc func(ctx context.Context, rawKey string) (*apiKeyIdentity, error)

// jwtAuthMiddleware also accepts a builder-minted "dk_..." API key in place
// of a JWT: the daemon exchanges it for the identity it represents instead of
// requiring the caller to run that exchange itself, so a key sent straight to
// /invoke (or any other route) just works. exchangeAPIKey may be nil (no
// API-key support, e.g. in tests that only care about JWTs).
func jwtAuthMiddleware(verifier *JWTVerifier, devMode bool, exchangeAPIKey apiKeyExchangeFunc) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tok := extractBearer(r)
			// Without an identity provider the caller is named by X-User-ID, except
			// for the end-user tokens this daemon signs itself: the public API acts
			// with one for each of its users, and losing it ran their turns as
			// "anonymous", where they could not see their agent nor their conversation.
			if verifier == nil && (exchangeAPIKey == nil || !strings.HasPrefix(tok, publicapi.TokenPrefix)) {
				next.ServeHTTP(w, r)
				return
			}
			if tok == "" {
				if devMode {
					next.ServeHTTP(w, r)
					return
				}
				writeError(w, http.StatusUnauthorized, "unauthorized", "missing bearer token")
				return
			}
			var claims *VerifierClaims
			var gatewayToken string
			var err error
			if exchangeAPIKey != nil && (strings.HasPrefix(tok, apiKeyPrefix) || strings.HasPrefix(tok, publicapi.TokenPrefix)) {
				var identity *apiKeyIdentity
				identity, err = exchangeAPIKey(r.Context(), tok)
				if err == nil {
					claims = identity.Claims
					gatewayToken = identity.GatewayToken
				}
			} else {
				claims, err = verifier.Verify(r.Context(), tok)
				if err == nil && claims != nil {
					if claims.ForwardToken {
						rememberUserAccessToken(claims.UserID, tok, claims.ExpiresAt)
					} else {
						r = withoutBearer(r)
					}
				}
			}
			// A token that does not verify is refused, dev mode or not: dev mode only
			// lets a request without any token through.
			if err != nil {
				writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
				return
			}
			if allowed, delegated := delegatedAgents(claims); delegated && !delegatedMayReach(r, allowed) {
				writeError(w, http.StatusForbidden, "delegated_token", "this token only works on this API, for the agents it was granted")
				return
			}
			ctx := withUserID(r.Context(), claims.UserID)
			ctx = withClaims(ctx, claims)
			// The gateway must never see the raw API key - only the JWT it
			// exchanged for. Absent for the plain-JWT path, where the caller's
			// own bearer already IS the right thing to forward (see
			// resolveGatewayJWT).
			ctx = withGatewayToken(ctx, gatewayToken)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// withoutBearer drops a verified token from the request, so that no handler
// can forward it: a host application's token is for the daemon alone.
func withoutBearer(r *http.Request) *http.Request {
	out := r.Clone(r.Context())
	out.Header.Del("Authorization")
	return out
}

func extractBearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if h == "" {
		return ""
	}
	const prefix = "Bearer "
	if len(h) < len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(h[len(prefix):])
}

type claimsKey struct{}

func withClaims(ctx context.Context, c *VerifierClaims) context.Context {
	return context.WithValue(ctx, claimsKey{}, c)
}

func ClaimsOf(ctx context.Context) *VerifierClaims {
	v, _ := ctx.Value(claimsKey{}).(*VerifierClaims)
	return v
}

type gatewayTokenKey struct{}

// withGatewayToken stashes the JWT an API key was exchanged for, so
// resolveGatewayJWT can forward THAT to the LLM gateway instead of the raw
// key that came in on the request (which the gateway has no way to verify).
func withGatewayToken(ctx context.Context, tok string) context.Context {
	if tok == "" {
		return ctx
	}
	return context.WithValue(ctx, gatewayTokenKey{}, tok)
}

func gatewayTokenOf(ctx context.Context) string {
	v, _ := ctx.Value(gatewayTokenKey{}).(string)
	return v
}

const (
	permImpersonate = "sessions:impersonate"
	permWildcard    = "*"
	roleService     = "service"
	actAsHeader     = "X-Act-As-User"
)

type actorKey struct{}

func withActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

func actorOf(ctx context.Context) string {
	v, _ := ctx.Value(actorKey{}).(string)
	return v
}

func callerCanImpersonate(c *VerifierClaims) bool {
	if c == nil {
		return false
	}
	for _, p := range c.Permissions {
		if p == permImpersonate || p == permWildcard {
			return true
		}
	}
	for _, r := range c.Roles {
		if r == roleService {
			return true
		}
	}
	return false
}

func (d *Daemon) actAsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actAs := strings.TrimSpace(r.Header.Get(actAsHeader))
		if actAs == "" {
			next.ServeHTTP(w, r)
			return
		}
		authOn := d.cfg != nil && d.cfg.Auth.Enabled
		if authOn && !callerCanImpersonate(ClaimsOf(r.Context())) {
			writeError(w, http.StatusForbidden, "forbidden", "impersonation not permitted for this caller")
			return
		}
		ctx := withActor(r.Context(), userIDOf(r.Context()))
		ctx = withUserID(ctx, actAs)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func writeJSON(w http.ResponseWriter, status int, body any) { apihttp.WriteJSON(w, status, body) }

func writeError(w http.ResponseWriter, status int, code, message string) {
	apihttp.WriteError(w, status, code, message)
}

func readJSON(r *http.Request, out any) error { return apihttp.ReadJSON(r, out) }

func readJSONLenient(r *http.Request, out any) error { return apihttp.ReadJSONLenient(r, out) }

func notImplemented(w http.ResponseWriter, feature string) {
	writeJSON(w, http.StatusNotImplemented, map[string]any{
		"error":   "not_implemented",
		"feature": feature,
		"message": "this endpoint is registered for client compatibility but requires the runtime; it will be implemented in a later iteration",
	})
}

func parseIntQuery(r *http.Request, key string, def int) int {
	return apihttp.ParseIntQuery(r, key, def)
}

func parseUint64Query(r *http.Request, key string, def uint64) uint64 {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def
	}
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil {
		return def
	}
	return n
}
