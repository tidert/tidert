package server

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

const signingKeyFile = ".preview-secret"

func (d *Daemon) signingKey() []byte {
	d.signingKeyOnce.Do(func() {
		d.signingKeyValue = d.loadOrCreateSigningKey()
	})
	return d.signingKeyValue
}

func randomSigningKey() []byte {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return b
}

func (d *Daemon) loadOrCreateSigningKey() []byte {
	root := ""
	if d.cfg != nil {
		root = d.cfg.Sessions.Root
	}
	if root == "" {
		return randomSigningKey()
	}
	p := filepath.Join(root, signingKeyFile)
	if data, err := os.ReadFile(p); err == nil {
		if b, derr := hex.DecodeString(strings.TrimSpace(string(data))); derr == nil && len(b) == 32 {
			return b
		}
	}
	b := randomSigningKey()
	if err := os.MkdirAll(root, 0o755); err == nil {
		_ = os.WriteFile(p, []byte(hex.EncodeToString(b)), 0o600)
	}
	return b
}

func (d *Daemon) sessionFolder(sid string) string {
	if d == nil || d.sessionStore == nil {
		return ""
	}
	lookupID := sid
	if root, _, isSub := sessionstore.SubAgentSession(sid); isSub {
		lookupID = root
	}
	state, err := d.sessionStore.State(lookupID)
	if err != nil {
		return ""
	}
	state.RLock()
	wd := state.Workdir
	state.RUnlock()
	return wd
}

func (d *Daemon) publicBaseURL() string {
	host, port := "127.0.0.1", 8000
	if d.cfg != nil {
		if base := strings.TrimSpace(d.cfg.Server.PublicBaseURL); base != "" {
			return strings.TrimRight(base, "/")
		}
		if d.cfg.Server.Host != "" {
			host = d.cfg.Server.Host
		}
		if d.cfg.Server.Port != 0 {
			port = d.cfg.Server.Port
		}
	}
	return fmt.Sprintf("http://%s:%d", host, port)
}

func escapePathSegments(rel string) string {
	segs := strings.Split(rel, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

func (d *Daemon) isBackgroundSession(_, sessionID string) bool {
	if d.gdb == nil || sessionID == "" {
		return false
	}
	root := sessionID
	if r, _, isSub := sessionstore.SubAgentSession(sessionID); isSub {
		root = r
	}
	if f := sessionLabels.Background; f != nil && f(d, root) {
		return true
	}
	return d.isChannelMemberSession(root)
}
