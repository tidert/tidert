package runtime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func agentCanReadFiles(agent *schema.Agent) bool {
	if agent == nil {
		return false
	}
	for _, m := range agent.Modules {
		if m.ID != "filesystem" {
			continue
		}
		if len(m.Tools) == 0 {
			return true
		}
		for _, t := range m.Tools {
			if t == "read" {
				return true
			}
		}
	}
	return false
}

const attachmentsDir = "attachments"

func latestUserAttachments(snap sessionstore.SessionSnapshot) []sessionstore.BlobRef {
	for i := len(snap.Messages) - 1; i >= 0; i-- {
		if snap.Messages[i].Role == "user" {
			return snap.Messages[i].Attachments
		}
	}
	return nil
}

// attachmentDescriptions lists the files the user attached across the WHOLE
// conversation (not just the latest message), so a file attached in an earlier
// turn stays usable — the files persist in the workdir across turns and the
// workdir is shared by every agent in the session. It lists only the user's
// actual attachment refs (never a raw directory scan), so a coding agent's
// project files or files an agent wrote are never mislabelled as attachments;
// each is confirmed present on disk before being advertised. No attachments →
// empty, so nothing changes for sessions that never attach a file.
func attachmentDescriptions(snap sessionstore.SessionSnapshot) []string {
	wd := strings.TrimSpace(snap.Workdir)
	if wd == "" {
		return nil
	}
	seen := map[string]struct{}{}
	names := attachmentNames(snap)
	var out []string
	for _, msg := range snap.Messages {
		if msg.Role != "user" {
			continue
		}
		for _, a := range msg.Attachments {
			name := names[a.Hash]
			if _, dup := seen[name]; dup {
				continue
			}
			fi, err := os.Stat(filepath.Join(wd, attachmentsDir, name))
			if err != nil || fi.IsDir() {
				continue
			}
			seen[name] = struct{}{}
			rel := filepath.ToSlash(filepath.Join(attachmentsDir, name))
			var meta []string
			if a.Mime != "" {
				meta = append(meta, a.Mime)
			}
			if a.Size > 0 {
				meta = append(meta, humanSize(a.Size))
			}
			if len(meta) > 0 {
				rel += " (" + strings.Join(meta, ", ") + ")"
			}
			if sub := unzipDirFor(filepath.Join(wd, attachmentsDir, name)); sub != "" {
				if st, err := os.Stat(filepath.Join(wd, attachmentsDir, sub)); err == nil && st.IsDir() {
					rel += " — already unpacked into " + filepath.ToSlash(filepath.Join(attachmentsDir, sub)) + "/, read the files there"
				}
			}
			out = append(out, rel)
		}
	}
	sort.Strings(out)
	return out
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func (e *Engine) materializeAttachments(ctx context.Context, snap sessionstore.SessionSnapshot) {
	MaterializeAttachments(ctx, e.Blobs, snap)
}

// MaterializeAttachments writes EVERY file the user attached anywhere in the
// conversation into the session's attachments/ folder — always, with no gate
// beyond having a workdir and a blob store. A file the user sends must land in
// attachments/ no matter what, and stay there for later turns. Idempotent: a
// file already on disk is skipped, so this stays cheap even on long sessions.
func MaterializeAttachments(ctx context.Context, blobs BlobLoader, snap sessionstore.SessionSnapshot) {
	wd := strings.TrimSpace(snap.Workdir)
	if wd == "" || blobs == nil {
		return
	}
	dir := filepath.Join(wd, attachmentsDir)
	seen := map[string]struct{}{}
	names := attachmentNames(snap)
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
				if sub := unzipDirFor(dest); sub != "" {
					_ = unpackAttachmentZip(dest, filepath.Join(dir, sub))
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
				if sub := unzipDirFor(dest); sub != "" {
					_ = unpackAttachmentZip(dest, filepath.Join(dir, sub))
				}
			}
		}
	}
}

// keepRecentImages leaves the max most recent photos the user sent; an older
// one is replaced by a line naming its file in attachments/, where it always
// is, so the agent opens it again with its tools when it needs it and old
// photos stop travelling with every call. max <= 0 keeps them all.
func keepRecentImages(msgs []sessionstore.Message, max int, names map[string]string) []sessionstore.Message {
	if max <= 0 {
		return msgs
	}
	isImage := func(mime string) bool { return strings.HasPrefix(mime, "image/") }
	where := func(a sessionstore.BlobRef) string {
		name := names[a.Hash]
		if name == "" {
			name = safeAttachmentName(a)
		}
		return filepath.ToSlash(filepath.Join(attachmentsDir, name))
	}
	out := msgs
	copied := false
	kept := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Role != "user" {
			continue
		}
		var gone []string
		var atts []sessionstore.BlobRef
		for j := len(m.Attachments) - 1; j >= 0; j-- {
			a := m.Attachments[j]
			if isImage(a.Mime) && kept >= max {
				gone = append(gone, where(a))
				continue
			}
			if isImage(a.Mime) {
				kept++
			}
			atts = append([]sessionstore.BlobRef{a}, atts...)
		}
		var parts []sessionstore.MessagePart
		for j := len(m.Parts) - 1; j >= 0; j-- {
			p := m.Parts[j]
			if p.Blob != nil && p.Type == sessionstore.PartTypeImage {
				if kept >= max {
					gone = append(gone, where(*p.Blob))
					continue
				}
				kept++
			}
			parts = append([]sessionstore.MessagePart{p}, parts...)
		}
		if len(gone) == 0 {
			continue
		}
		if !copied {
			out = append([]sessionstore.Message(nil), msgs...)
			copied = true
		}
		note := "[earlier photos, not shown again: " + strings.Join(gone, ", ") + "; open one with your image tools to see it again]"
		m.Attachments = atts
		if len(m.Parts) > 0 {
			m.Parts = append(parts, sessionstore.MessagePart{Type: sessionstore.PartTypeText, Text: note})
		} else {
			m.Content = strings.TrimSpace(m.Content + "\n" + note)
		}
		out[i] = m
	}
	return out
}

func attachmentNames(snap sessionstore.SessionSnapshot) map[string]string {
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
			name := safeAttachmentName(a)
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

func safeAttachmentName(a sessionstore.BlobRef) string {
	name := filepath.Base(strings.TrimSpace(a.Name))
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, "/") {
		return a.Hash
	}
	return name
}
