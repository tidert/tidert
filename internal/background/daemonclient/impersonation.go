package daemonclient

import (
	"encoding/base64"
	"encoding/json"
	"strings"
)

func CanImpersonate(jwt string) bool {
	claims := decodeJWTClaims(jwt)
	if claims == nil {
		return false
	}
	for _, p := range claimStrings(claims["perms"], claims["permissions"]) {
		if p == "sessions:impersonate" || p == "*" {
			return true
		}
	}
	for _, r := range claimStrings(claims["roles"]) {
		if r == "service" {
			return true
		}
	}
	return false
}

func decodeJWTClaims(token string) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		if raw, err = base64.URLEncoding.DecodeString(parts[1]); err != nil {
			return nil
		}
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m
}

func claimStrings(vals ...any) []string {
	var out []string
	for _, v := range vals {
		switch t := v.(type) {
		case string:
			if t != "" {
				out = append(out, t)
			}
		case []any:
			for _, e := range t {
				if s, ok := e.(string); ok && s != "" {
					out = append(out, s)
				}
			}
		case []string:
			for _, s := range t {
				if s != "" {
					out = append(out, s)
				}
			}
		}
	}
	return out
}
