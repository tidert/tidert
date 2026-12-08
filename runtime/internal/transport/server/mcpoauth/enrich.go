package mcpoauth

import (
	"context"
	"net/url"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/brand"
)

const discoveryCallbackPath = "/api/oauth/mcp/callback"

type ServerURLLookup func(appID, serverID string) string

type ctxKey int

const ctxServerURLKey ctxKey = iota

func WithServerURL(ctx context.Context, rawURL string) context.Context {
	return context.WithValue(ctx, ctxServerURLKey, rawURL)
}

func serverURLFromCtx(ctx context.Context) string {
	s, _ := ctx.Value(ctxServerURLKey).(string)
	return s
}

func (s *Service) SetServerURLLookup(fn ServerURLLookup) { s.serverURL = fn }

func (s *Service) SetRedirectBase(base string) { s.redirectB = strings.TrimRight(base, "/") }

func (s *Service) SetPieceRedirectURL(u string) { s.pieceRedirectURL = strings.TrimRight(u, "/") }

func (s *Service) discoveryRedirectURI() string { return s.redirectB + discoveryCallbackPath }

func (s *Service) enrich(ctx context.Context, cfg *schema.MCPAuthConfig, appID, serverID string) (*schema.MCPAuthConfig, error) {
	if ra := resolveAuth(cfg); ra.AuthorizeURL != "" && ra.ClientID != "" {
		return cfg, nil
	}
	if s.discoverer == nil || s.clients == nil {
		return cfg, nil
	}
	serverURL := serverURLFromCtx(ctx)
	if serverURL == "" && s.serverURL != nil {
		serverURL = s.serverURL(appID, serverID)
	}
	if serverURL == "" {
		return cfg, nil
	}

	disc, err := s.discoverer.discover(ctx, serverURL)
	if err != nil {
		return nil, err
	}
	redirectURI := cfg.RedirectURI
	if redirectURI == "" {
		redirectURI = s.discoveryRedirectURI()
	}
	scope := scopeString(cfg.Scopes, disc)
	client, err := s.clients.getOrRegister(ctx, disc.meta, brand.Name(), redirectURI, scope)
	if err != nil {
		return nil, err
	}

	out := *cfg
	out.Provider = providerKey(cfg.Provider, disc.meta.Issuer)
	out.AuthorizeURL = disc.meta.AuthorizationEndpoint
	out.TokenURL = disc.meta.TokenEndpoint
	if out.Resource == "" {
		out.Resource = disc.resource
	}
	if out.RevokeURL == "" {
		out.RevokeURL = disc.meta.RevocationEndpoint
	}
	out.ClientID = client.ClientID
	out.ClientSecret = client.ClientSecret
	out.RedirectURI = redirectURI
	if len(out.Scopes) == 0 && scope != "" {
		out.Scopes = strings.Fields(scope)
	}
	pkce := disc.meta.supportsS256()
	out.PKCE = &pkce
	if client.ClientSecret == "" {
		out.TokenAuthMethod = "none"
	}
	return &out, nil
}

func (s *Service) ProviderKeyResolved(ctx context.Context, cfg *schema.MCPAuthConfig, appID, serverID string) string {
	if cfg != nil && cfg.Type == schema.MCPAuthHostToken {
		return hostTokenKey(appID, serverID)
	}
	enriched, err := s.enrich(ctx, cfg, appID, serverID)
	if err != nil {
		return ProviderOf(cfg)
	}
	return resolveAuth(enriched).Provider
}

func providerKey(configured, issuer string) string {
	if configured != "" {
		return configured
	}
	if h := hostOf(issuer); h != "" {
		return "mcp:" + h
	}
	return "custom"
}

func scopeString(configured []string, disc discoveredAuth) string {
	if len(configured) > 0 {
		return strings.Join(configured, " ")
	}
	if len(disc.resourceScopes) > 0 {
		return strings.Join(disc.resourceScopes, " ")
	}
	return ""
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}
