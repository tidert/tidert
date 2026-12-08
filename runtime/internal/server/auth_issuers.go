package server

import (
	"log/slog"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

// trustedIssuers turns the auth config into the issuers the daemon trusts and
// the key sets to keep fresh: the daemon's own issuer (auth.issuer), whose
// users are the daemon's users and whose claims count, then each of
// auth.issuers, whose users are namespaced by their subject prefix and whose tokens must expire.
func trustedIssuers(cfg *config.Config, logger *slog.Logger) ([]TrustedIssuer, []*JWKS) {
	var (
		trusted []TrustedIssuer
		sets    []*JWKS
	)
	keysOf := func(issuer, url string) *JWKS {
		keys := NewJWKS(JWKSConfig{
			Issuer:          issuer,
			JWKSURL:         url,
			RefreshInterval: cfg.Auth.JWKSRefreshInterval,
			FailureBackoff:  cfg.Auth.JWKSFailureBackoff,
			Logger:          logger,
		})
		sets = append(sets, keys)
		return keys
	}
	if cfg.Auth.Issuer != "" {
		trusted = append(trusted, TrustedIssuer{
			ID:           "fluxrt",
			Issuer:       cfg.Auth.Issuer,
			Audience:     cfg.Auth.Audience,
			UserIDClaim:  cfg.Auth.UserIDClaim,
			TrustClaims:  true,
			ForwardToken: true,
			JWKS:         keysOf(cfg.Auth.Issuer, cfg.Auth.JWKSURL),
		})
	}
	for _, is := range cfg.Auth.Issuers {
		trusted = append(trusted, TrustedIssuer{
			ID:            is.ID,
			Issuer:        is.Issuer,
			Audience:      is.Audience,
			UserIDClaim:   is.UserIDClaim,
			SubjectPrefix: is.SubjectPrefix,
			TenantClaim:   is.TenantClaim,
			RequireTenant: is.TenantClaim != "",
			RequireExpiry: true,
			TrustClaims:   is.TrustClaims,
			AllowedFor:    is.AllowedFor,
			JWKS:          keysOf(is.Issuer, is.JWKSURL),
		})
	}
	return trusted, sets
}
