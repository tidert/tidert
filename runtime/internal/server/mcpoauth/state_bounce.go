package mcpoauth

import (
	"encoding/base64"
	"net/url"
	"strings"
)

// outwardOAuthState is the state value sent to OAuth providers. When the
// daemon uses the hosted bounce (oauth.piece_redirect_url), we append
// ".<b64url(daemonBase)>" so the hosted bounce forwards the callback to this
// daemon's real address instead of its 127.0.0.1:8000 fallback - the desktop
// app binds a per-launch free port (18642, 20365, ...), never 8000, so that
// fallback only ever matched the raw dev daemon's default.
func (s *Service) outwardOAuthState(random string) string {
	base := strings.TrimRight(s.redirectB, "/")
	if s.pieceRedirectURL == "" || !EncodeDaemonBaseInOAuthState(base) {
		return random
	}
	enc := base64.RawURLEncoding.EncodeToString([]byte(base))
	return random + "." + enc
}

// EncodeDaemonBaseInOAuthState reports whether base is a well-formed origin
// that should be embedded in OAuth state for the hosted bounce.
func EncodeDaemonBaseInOAuthState(base string) bool {
	if base == "" {
		return false
	}
	u, err := url.Parse(base)
	return err == nil && u.Hostname() != ""
}
