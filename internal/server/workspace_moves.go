package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	movesLedgerCap  = 2000
	movesMaxHops    = 5
	trashMovePrefix = "trash:"
)

type moveRecord struct {
	From string `json:"from"`
	To   string `json:"to"`
	At   string `json:"at"`
}

var movesMu sync.Mutex

func movesPath(wd string) string {
	return filepath.Join(wd, ".fluxrt", "moves.json")
}

func readMoves(wd string) []moveRecord {
	b, err := os.ReadFile(movesPath(wd))
	if err != nil {
		return nil
	}
	var out []moveRecord
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

// recordMove remembers that a file or folder moved (to "" means trashed under
// trashID) so links made before the move keep resolving.
func recordMove(wd, from, to string) {
	from, to = strings.Trim(filepath.ToSlash(from), "/"), strings.Trim(filepath.ToSlash(to), "/")
	if wd == "" || from == "" || to == "" || from == to {
		return
	}
	movesMu.Lock()
	defer movesMu.Unlock()
	recs := append(readMoves(wd), moveRecord{From: from, To: to, At: time.Now().UTC().Format(time.RFC3339)})
	if len(recs) > movesLedgerCap {
		recs = recs[len(recs)-movesLedgerCap:]
	}
	b, err := json.Marshal(recs)
	if err != nil {
		return
	}
	p := movesPath(wd)
	if os.MkdirAll(filepath.Dir(p), 0o755) != nil {
		return
	}
	tmp := p + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, p)
	}
}

// resolveMoved follows the moves ledger from a path that no longer exists to
// where it lives now, or to the trash entry holding it.
func resolveMoved(wd, rel string) (now string, trashID string, ok bool) {
	recs := readMoves(wd)
	cur := strings.Trim(filepath.ToSlash(rel), "/")
	for hop := 0; hop < movesMaxHops; hop++ {
		next := ""
		for i := len(recs) - 1; i >= 0; i-- {
			r := recs[i]
			switch {
			case cur == r.From:
				next = r.To
			case strings.HasPrefix(cur, r.From+"/"):
				if strings.HasPrefix(r.To, trashMovePrefix) {
					next = r.To
				} else {
					next = r.To + cur[len(r.From):]
				}
			default:
				continue
			}
			break
		}
		if next == "" {
			return "", "", false
		}
		if strings.HasPrefix(next, trashMovePrefix) {
			return "", strings.TrimPrefix(next, trashMovePrefix), true
		}
		if _, err := os.Stat(filepath.Join(wd, filepath.FromSlash(next))); err == nil {
			return next, "", true
		}
		cur = next
	}
	return "", "", false
}
