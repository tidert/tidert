package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

func delegatedAgents(c *VerifierClaims) (map[string]bool, bool) {
	if c == nil || c.Raw == nil {
		return nil, false
	}
	if _, ok := c.Raw["act"]; !ok {
		return nil, false
	}
	allowed := map[string]bool{}
	if list, ok := c.Raw["agents"].([]any); ok {
		for _, a := range list {
			if s, ok := a.(string); ok && s != "" {
				allowed[s] = true
			}
		}
	}
	return allowed, true
}

func delegatedMayReach(r *http.Request, allowed map[string]bool) bool {
	path := r.URL.Path
	if path == "/v1" || strings.HasPrefix(path, "/v1/") {
		return true
	}
	if v1PrincipalOf(r.Context()) == nil {
		return false
	}
	if rest, ok := strings.CutPrefix(path, "/api/apps/"); ok {
		app, _, _ := strings.Cut(rest, "/")
		return allowed[app]
	}
	return true
}

func connectedAppName(c *VerifierClaims) string {
	if c == nil || c.Raw == nil {
		return ""
	}
	act, ok := c.Raw["act"].(map[string]any)
	if !ok {
		return ""
	}
	name, _ := act["client_name"].(string)
	if name == "" {
		id, _ := act["client_id"].(string)
		if u, err := url.Parse(id); err == nil && u.Hostname() != "" {
			name = u.Hostname()
		}
	}
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, strings.TrimSpace(name))
	if len([]rune(name)) > 60 {
		name = string([]rune(name)[:60])
	}
	if name == "" {
		name = "application"
	}
	return name
}

type recordAgentGuardKey struct{}

var errAgentNotGranted = errors.New("this belongs to an agent this connection was not given")

func withRecordAgentGuard(ctx context.Context, allowed func(app string) bool) context.Context {
	return context.WithValue(ctx, recordAgentGuardKey{}, allowed)
}

func recordAgentGuard(ctx context.Context) func(string) bool {
	g, _ := ctx.Value(recordAgentGuardKey{}).(func(string) bool)
	return g
}

func taskActorFor(ctx context.Context, userID string) string {
	c := ClaimsOf(ctx)
	if c == nil {
		if p := v1PrincipalOf(ctx); p != nil {
			c = p.Claims
		}
	}
	if _, delegated := delegatedAgents(c); delegated {
		return "app:" + connectedAppName(c)
	}
	return userID
}
