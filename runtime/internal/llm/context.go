package llm

import "context"

type userJWTCtxKey struct{}

func WithUserJWT(ctx context.Context, jwt string) context.Context {
	if jwt == "" {
		return ctx
	}
	return context.WithValue(ctx, userJWTCtxKey{}, jwt)
}

func UserJWTFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	s, _ := ctx.Value(userJWTCtxKey{}).(string)
	return s
}

var FreshUserJWT func(string) string

func FreshJWT(jwt string) string {
	if jwt == "" || FreshUserJWT == nil {
		return jwt
	}
	return FreshUserJWT(jwt)
}
