package server

import (
	"context"
	"errors"

	"github.com/fluxrt/fluxrt/runtime/internal/server/mcpoauth"
)

func (d *Daemon) linkedAccount(ctx context.Context, userID, provider string) *mcpoauth.Token {
	if d.mcpOAuth == nil || userID == "" {
		return nil
	}
	tok, err := d.mcpOAuth.GetToken(ctx, userID, provider)
	if err != nil {
		return nil
	}
	return tok
}

func (d *Daemon) saveLinkedAccount(ctx context.Context, userID, provider, token string, extra map[string]string) error {
	if d.mcpOAuth == nil {
		return errors.New("the credential vault is not available")
	}
	return d.mcpOAuth.SetManual(ctx, userID, provider, &mcpoauth.Token{AccessToken: token, Extra: extra})
}
