package credentials

import "context"

type ctxKey struct{}

var resolvedKey = ctxKey{}

func WithResolved(ctx context.Context, r Resolved) context.Context {
	return context.WithValue(ctx, resolvedKey, r)
}

func FromContext(ctx context.Context) (Resolved, bool) {
	v, ok := ctx.Value(resolvedKey).(Resolved)
	return v, ok
}
