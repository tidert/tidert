package skills

import (
	"context"

	"github.com/fluxrt/fluxrt/runtime/internal/runtime/context/meta"
)

type UserLoader interface {
	Load(ctx context.Context, appID, userID, command string) (meta.SkillEntry, bool, error)
}

type UserLoaderFunc func(ctx context.Context, appID, userID, command string) (meta.SkillEntry, bool, error)

func (f UserLoaderFunc) Load(ctx context.Context, appID, userID, command string) (meta.SkillEntry, bool, error) {
	return f(ctx, appID, userID, command)
}

type LayeredLoader struct {
	User UserLoader
	App  *BundleLoader
}

func NewLayered(user UserLoader, app *BundleLoader) *LayeredLoader {
	return &LayeredLoader{User: user, App: app}
}

func (l *LayeredLoader) Load(ctx context.Context, appID, userID, command string) (meta.SkillEntry, error) {
	if l.User != nil && userID != "" {
		if entry, found, err := l.User.Load(ctx, appID, userID, command); err == nil && found {
			return entry, nil
		}
	}
	return l.App.Load(ctx, appID, userID, command)
}

var _ meta.SkillLoader = (*LayeredLoader)(nil)
