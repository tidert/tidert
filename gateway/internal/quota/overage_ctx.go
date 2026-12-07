package quota

import "context"

// overageCtxKey tags a request that the gate allowed PAST the plan limit
// because the user's USD wallet had balance. The post-response recorder reads
// it to know it must debit the wallet by the request's real cost. Threading it
// through the context keeps the hot path free of any extra lookup for the
// common (within-plan) request.
type overageCtxKey struct{}

// WithOverageMode marks the request context as served on the overage wallet.
func WithOverageMode(ctx context.Context) context.Context {
	return context.WithValue(ctx, overageCtxKey{}, true)
}

// IsOverageMode reports whether this request was served on the overage wallet.
func IsOverageMode(ctx context.Context) bool {
	v, _ := ctx.Value(overageCtxKey{}).(bool)
	return v
}

// sessionCtxKey carries the caller's session id (X-Runtime-Session-Id) so the
// gate can enforce per-plan concurrency (distinct active sessions) purely from
// RAM. Empty when the header is absent — concurrency is then simply not checked.
type sessionCtxKey struct{}

// WithSessionID tags the request context with its session id.
func WithSessionID(ctx context.Context, sid string) context.Context {
	if sid == "" {
		return ctx
	}
	return context.WithValue(ctx, sessionCtxKey{}, sid)
}

// SessionIDFromContext returns the request's session id, or "" if none.
func SessionIDFromContext(ctx context.Context) string {
	v, _ := ctx.Value(sessionCtxKey{}).(string)
	return v
}
