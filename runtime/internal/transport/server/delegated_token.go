package server

import (
	"errors"
	"net/http"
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

type recordAgentGuardKey struct{}

var errAgentNotGranted = errors.New("this belongs to an agent this connection was not given")
