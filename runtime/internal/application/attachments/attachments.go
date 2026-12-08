// Package attachments writes the files a user sends into the session's attachments/ folder.
package attachments

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

// Dir is the folder of the session workdir that holds the user's files.
const Dir = "attachments"

type BlobLoader interface {
	LoadBlob(ctx context.Context, hash string) ([]byte, error)
}

// Materialize writes EVERY file the user attached anywhere in the
// conversation into the session's attachments/ folder — always, with no gate
// beyond having a workdir and a blob store. A file the user sends must land in
// attachments/ no matter what, and stay there for later turns. Idempotent: a
// file already on disk is skipped, so this stays cheap even on long sessions.
func Materialize(ctx context.Context, blobs BlobLoader, snap sessionstore.SessionSnapshot) {
	wd := strings.TrimSpace(snap.Workdir)
	if wd == "" || blobs == nil {
		return
	}
	dir := filepath.Join(wd, Dir)
	seen := map[string]struct{}{}
	names := Names(snap)
	dirReady := false
	for _, msg := range snap.Messages {
		if msg.Role != "user" {
			continue
		}
		for _, a := range msg.Attachments {
			name := names[a.Hash]
			if _, dup := seen[name]; dup {
				continue
			}
			seen[name] = struct{}{}
			dest := filepath.Join(dir, name)
			if fi, err := os.Stat(dest); err == nil && !fi.IsDir() && fi.Size() > 0 {
				if sub := UnzipDirFor(dest); sub != "" {
					_ = unpackZip(dest, filepath.Join(dir, sub))
				}
				continue
			}
			data, err := blobs.LoadBlob(ctx, a.Hash)
			if err != nil || len(data) == 0 {
				continue
			}
			if !dirReady {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					return
				}
				dirReady = true
			}
			if os.WriteFile(dest, data, 0o644) == nil {
				if sub := UnzipDirFor(dest); sub != "" {
					_ = unpackZip(dest, filepath.Join(dir, sub))
				}
			}
		}
	}
}

func Names(snap sessionstore.SessionSnapshot) map[string]string {
	byHash := map[string]string{}
	owner := map[string]string{}
	for _, msg := range snap.Messages {
		if msg.Role != "user" {
			continue
		}
		for _, a := range msg.Attachments {
			if _, done := byHash[a.Hash]; done {
				continue
			}
			name := SafeName(a)
			if h, taken := owner[name]; taken && h != a.Hash {
				ext := filepath.Ext(name)
				short := a.Hash
				if len(short) > 8 {
					short = short[:8]
				}
				name = strings.TrimSuffix(name, ext) + "-" + short + ext
			}
			owner[name] = a.Hash
			byHash[a.Hash] = name
		}
	}
	return byHash
}

func SafeName(a sessionstore.BlobRef) string {
	name := filepath.Base(strings.TrimSpace(a.Name))
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, "/") {
		return a.Hash
	}
	return name
}
