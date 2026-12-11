package mcpoauth

import (
	"context"
	"errors"
	"time"

	"github.com/tidert/tidert/runtime/internal/infrastructure/module/service"
)

// ErrHostTokenNeeded: the host application has not deposited a token for this
// user, or the one it deposited has expired.
var ErrHostTokenNeeded = errors.New("no valid token of this user: the host application has to send a new one")

// hostTokenKey is where a deposited token is kept: no other app or server ever
// reads it.
func hostTokenKey(appID, serverID string) string { return "host:" + appID + ":" + serverID }

func (s *Service) hostToken(ctx context.Context, userID, appID, serverID string) (*service.AuthContext, error) {
	tok, err := s.tokens.Get(ctx, userID, hostTokenKey(appID, serverID))
	if err != nil {
		return nil, err
	}
	if tok == nil || tok.AccessToken == "" || (tok.ExpiresAt != 0 && time.Now().Unix() >= tok.ExpiresAt) {
		return nil, ErrHostTokenNeeded
	}
	return &service.AuthContext{
		Token: tok.AccessToken, TokenType: tokenTypeOr(tok.TokenType), ExpiresAt: tok.ExpiresAt,
		Provider: hostTokenKey(appID, serverID),
	}, nil
}
