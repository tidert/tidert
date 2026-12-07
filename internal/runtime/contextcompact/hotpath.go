package contextcompact

import "context"

type hotPathKey struct{}

func WithHotPath(ctx context.Context) context.Context {
	return context.WithValue(ctx, hotPathKey{}, true)
}

func IsHotPath(ctx context.Context) bool {
	v, _ := ctx.Value(hotPathKey{}).(bool)
	return v
}
