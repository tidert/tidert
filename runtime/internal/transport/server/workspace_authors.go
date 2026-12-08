package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

const authorsLedgerCap = 5000

type fileAuthor struct {
	Type   string `json:"type"`
	Handle string `json:"handle,omitempty"`
	App    string `json:"app,omitempty"`
	User   string `json:"user,omitempty"`
}

type authorRecord struct {
	CreatedBy  *fileAuthor `json:"created_by,omitempty"`
	CreatedAt  string      `json:"created_at,omitempty"`
	ModifiedBy *fileAuthor `json:"modified_by,omitempty"`
	ModifiedAt string      `json:"modified_at,omitempty"`
}

var authorsMu sync.Mutex

func authorsPath(wd string) string {
	return filepath.Join(wd, ".fluxrt", "authors.json")
}

func readAuthors(wd string) map[string]authorRecord {
	b, err := os.ReadFile(authorsPath(wd))
	if err != nil {
		return map[string]authorRecord{}
	}
	var out map[string]authorRecord
	if json.Unmarshal(b, &out) != nil || out == nil {
		return map[string]authorRecord{}
	}
	return out
}

func writeAuthors(wd string, recs map[string]authorRecord) {
	if len(recs) > authorsLedgerCap {
		for rel := range recs {
			if _, err := os.Stat(filepath.Join(wd, filepath.FromSlash(rel))); err != nil {
				delete(recs, rel)
			}
		}
	}
	b, err := json.Marshal(recs)
	if err != nil {
		return
	}
	p := authorsPath(wd)
	if os.MkdirAll(filepath.Dir(p), 0o755) != nil {
		return
	}
	tmp := p + ".tmp"
	if os.WriteFile(tmp, b, 0o644) != nil {
		return
	}
	_ = os.Rename(tmp, p)
}

func recordAuthors(wd string, a fileAuthor, rels ...string) {
	if wd == "" || len(rels) == 0 || a.Type == "" {
		return
	}
	authorsMu.Lock()
	defer authorsMu.Unlock()
	recs := readAuthors(wd)
	now := time.Now().UTC().Format(time.RFC3339)
	for _, rel := range rels {
		if rel == "" || isShadowRel(rel) {
			continue
		}
		who := a
		rec := recs[rel]
		if rec.CreatedBy == nil {
			rec.CreatedBy, rec.CreatedAt = &who, now
		}
		rec.ModifiedBy, rec.ModifiedAt = &who, now
		recs[rel] = rec
	}
	writeAuthors(wd, recs)
}

func moveAuthors(wd, from, to string) {
	if wd == "" || from == "" || to == "" || from == to {
		return
	}
	authorsMu.Lock()
	defer authorsMu.Unlock()
	recs := readAuthors(wd)
	moved := false
	prefix := from + "/"
	for rel, rec := range recs {
		switch {
		case rel == from:
			delete(recs, rel)
			recs[to] = rec
			moved = true
		case len(rel) > len(prefix) && rel[:len(prefix)] == prefix:
			delete(recs, rel)
			recs[to+"/"+rel[len(prefix):]] = rec
			moved = true
		}
	}
	if moved {
		writeAuthors(wd, recs)
	}
}

func userAuthor(userID string) fileAuthor {
	return fileAuthor{Type: "user", User: userID}
}

func (d *Daemon) agentAuthorOf(sid string) *fileAuthor {
	root := sid
	if r, _, isSub := sessionstore.SubAgentSession(sid); isSub {
		root = r
	}
	if d.gdb != nil {
		var m models.ChannelMemberSession
		if err := d.gdb.Where("member_session = ?", root).First(&m).Error; err == nil {
			return &fileAuthor{Type: "agent", Handle: m.Handle, App: m.MemberApp}
		}
	}
	if _, app, err := d.sessionOwnerApp(root); err == nil && app != "" {
		return &fileAuthor{Type: "agent", App: app}
	}
	return nil
}

type authoringNotifier struct {
	d    *Daemon
	next tool.FileChangeNotifier
}

func (n authoringNotifier) FileChanged(sessionID, workdir string, paths ...string) {
	if len(paths) > 0 {
		if a := n.d.agentAuthorOf(sessionID); a != nil {
			recordAuthors(workdir, *a, paths...)
		}
		root := sessionID
		if r, _, isSub := sessionstore.SubAgentSession(sessionID); isSub {
			root = r
		}
		n.d.filesWritten(root, paths)
	}
	n.next.FileChanged(sessionID, workdir, paths...)
}
