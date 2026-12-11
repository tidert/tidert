package server

import (
	"crypto/ecdsa"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/tidert/tidert/runtime/internal/platform/config"
)

const gatewayTokenRenewBefore = 90 * time.Second

const gatewayTokenSweepEvery = 10 * time.Minute

type GatewayTokens struct {
	issuer    string
	audience  string
	ttl       time.Duration
	key       *ecdsa.PrivateKey
	jwk       map[string]string
	cache     sync.Map
	profiles  sync.Map
	lastSweep atomic.Int64
	now       func() time.Time
}

type gatewayProfile struct {
	email, name string
}

func (g *GatewayTokens) Saw(userID, email, name string) {
	if g == nil || userID == "" || (email == "" && name == "") {
		return
	}
	p := gatewayProfile{email: email, name: name}
	if prev, ok := g.profiles.Load(userID); ok && prev.(gatewayProfile) == p {
		return
	}
	g.profiles.Store(userID, p)
	g.cache.Range(func(k, _ any) bool {
		if key := k.(string); strings.HasPrefix(key, userID+"\x00") {
			g.cache.Delete(k)
		}
		return true
	})
}

type gatewayTokenEntry struct {
	token string
	exp   time.Time
}

func NewGatewayTokens(cfg config.GatewayTokens) (*GatewayTokens, error) {
	key, err := loadOrCreateSigningKey(cfg.KeyFile)
	if err != nil {
		return nil, err
	}
	jwk, err := publicJWK(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	return &GatewayTokens{
		issuer: strings.TrimRight(cfg.Issuer, "/"), audience: cfg.Audience, ttl: cfg.TokenTTL,
		key: key, jwk: jwk, now: time.Now,
	}, nil
}

func (g *GatewayTokens) publicKey() map[string]string {
	if g == nil {
		return nil
	}
	return g.jwk
}

func (g *GatewayTokens) For(userID, owner string) (string, error) {
	if g == nil {
		return "", errors.New("gateway tokens: not configured")
	}
	if userID == "" {
		return "", errors.New("gateway tokens: no user")
	}
	embed := strings.HasPrefix(userID, embedUserPrefix)
	if embed && owner == "" {
		return "", errors.New("gateway tokens: an end user needs the owner who pays for it")
	}
	if !embed {
		owner = ""
	}
	now := g.now()
	cacheKey := userID + "\x00" + owner
	if v, ok := g.cache.Load(cacheKey); ok {
		if e := v.(gatewayTokenEntry); e.exp.Sub(now) > gatewayTokenRenewBefore {
			return e.token, nil
		}
	}
	exp := now.Add(g.ttl)
	claims := jwt.MapClaims{
		"iss": g.issuer, "sub": userID, "aud": g.audience,
		"iat": now.Unix(), "exp": exp.Unix(), "jti": uuid.NewString(),
	}
	if v, ok := g.profiles.Load(userID); ok {
		p := v.(gatewayProfile)
		if p.email != "" {
			claims["email"] = p.email
		}
		if p.name != "" {
			claims["name"] = p.name
		}
	}
	if embed {
		claims["token_use"] = "embed_user"
		claims["owner"] = owner
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	tok.Header["kid"] = g.jwk["kid"]
	signed, err := tok.SignedString(g.key)
	if err != nil {
		return "", err
	}
	g.cache.Store(cacheKey, gatewayTokenEntry{token: signed, exp: exp})
	g.sweep(now)
	return signed, nil
}

func (g *GatewayTokens) Renew(token string) (string, bool) {
	if g == nil {
		return "", false
	}
	claims, ok := g.own(token)
	if !ok {
		return "", false
	}
	exp, _ := claims.GetExpirationTime()
	if exp != nil && exp.Sub(g.now()) > gatewayTokenRenewBefore {
		return token, true
	}
	sub, _ := claims.GetSubject()
	owner, _ := claims["owner"].(string)
	fresh, err := g.For(sub, owner)
	if err != nil {
		return "", false
	}
	return fresh, true
}

func (g *GatewayTokens) own(token string) (jwt.MapClaims, bool) {
	claims := jwt.MapClaims{}
	_, err := jwt.ParseWithClaims(token, claims, func(*jwt.Token) (any, error) { return &g.key.PublicKey, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodES256.Alg()}), jwt.WithoutClaimsValidation())
	if err != nil {
		return nil, false
	}
	iss, _ := claims.GetIssuer()
	aud, _ := claims.GetAudience()
	return claims, iss == g.issuer && len(aud) == 1 && aud[0] == g.audience
}

func (g *GatewayTokens) sweep(now time.Time) {
	last := g.lastSweep.Load()
	if last != 0 && now.Sub(time.Unix(0, last)) < gatewayTokenSweepEvery {
		return
	}
	if !g.lastSweep.CompareAndSwap(last, now.UnixNano()) {
		return
	}
	g.cache.Range(func(k, v any) bool {
		if e, ok := v.(gatewayTokenEntry); ok && !e.exp.After(now) {
			g.cache.Delete(k)
		}
		return true
	})
}
