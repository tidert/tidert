package mcpoauth

import (
	"context"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/module/service"
)

type ServerAuthLookup func(appID, serverID string) *schema.MCPAuthConfig

func (s *Service) SetServerAuthLookup(fn ServerAuthLookup) { s.serverAuth = fn }

func (s *Service) ResolveAuth(ctx context.Context, userID, appID, moduleID, toolName string) (*service.AuthContext, *service.AuthChallenge, error) {
	if moduleID != "mcp" || userID == "" || s.serverAuth == nil {
		return nil, nil, nil
	}
	serverID := serverFromTool(toolName)
	if serverID == "" {
		return nil, nil, nil
	}
	cfg := s.serverAuth(appID, serverID)
	if cfg != nil && cfg.Type == schema.MCPAuthHostToken {
		ac, err := s.hostToken(ctx, userID, appID, serverID)
		return ac, nil, err
	}
	if cfg == nil || cfg.Type != schema.MCPAuthOAuth2 {
		return nil, nil, nil
	}
	enriched, err := s.enrich(ctx, cfg, appID, serverID)
	if err != nil {
		return nil, nil, err
	}
	ra := resolveAuth(enriched)
	provider := ra.Provider

	tok, err := s.tokens.Get(ctx, userID, provider)
	if err != nil {
		return nil, nil, err
	}
	if tok != nil && tok.AccessToken != "" {
		fresh, rerr := s.flow.refreshIfNeeded(ctx, ra, tok)
		if rerr == nil && fresh != nil {
			if fresh != tok {
				_ = s.tokens.Set(ctx, userID, provider, fresh)
			}
			return &service.AuthContext{
				Token:        fresh.AccessToken,
				TokenType:    tokenTypeOr(fresh.TokenType),
				EnvTokenVar:  ra.EnvTokenVar,
				ExpiresAt:    fresh.ExpiresAt,
				Provider:     provider,
				RefreshToken: fresh.RefreshToken,
				Scope:        fresh.Scope,
				ClientID:     ra.ClientID,
				ClientSecret: ra.ClientSecret,
			}, nil, nil
		}
	}

	authURL, state, aerr := s.Authorize(ctx, cfg, userID, appID, serverID)
	if aerr != nil {
		return nil, nil, aerr
	}
	return nil, &service.AuthChallenge{
		Provider: provider, ServerID: serverID, AuthURL: authURL, State: state,
	}, nil
}

func tokenTypeOr(t string) string {
	if t == "" {
		return "Bearer"
	}
	return t
}

func serverFromTool(name string) string {
	before, _, found := strings.Cut(name, "__")
	if !found {
		return ""
	}
	return strings.TrimPrefix(before, "mcp_")
}
