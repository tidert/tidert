package runtime

import (
	"context"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

type engineAppCaller struct {
	engine *Engine
}

func NewAppCaller(e *Engine) *engineAppCaller {
	return &engineAppCaller{engine: e}
}

func (c *engineAppCaller) Call(ctx context.Context, callerAppID, calledAppID, prompt, userID string) (string, error) {
	res, err := c.engine.InvokeOneShot(ctx, OneShotInvokeRequest{
		CallerAppID: callerAppID,
		TargetAppID: calledAppID,
		UserID:      userID,
		UserJWT:     llm.UserJWTFromContext(ctx),
		Input:       prompt,
	})
	if err != nil {
		return "", err
	}
	return res.Content, nil
}
