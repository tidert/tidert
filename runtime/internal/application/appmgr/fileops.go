package appmgr

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/gitrepo"
)

func copyDirVerbatim(src, dst string) error {
	srcAbs, err := filepath.Abs(src)
	if err != nil {
		return fmt.Errorf("abs source: %w", err)
	}
	info, err := os.Stat(srcAbs)
	if err != nil {
		return fmt.Errorf("stat source: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("source is not a directory: %s", srcAbs)
	}

	if err := os.RemoveAll(dst); err != nil {
		return fmt.Errorf("wipe dest: %w", err)
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return fmt.Errorf("mkdir dest: %w", err)
	}

	return filepath.Walk(srcAbs, func(path string, fi os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcAbs, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)

		if fi.IsDir() {
			return os.MkdirAll(target, fi.Mode().Perm())
		}
		return copyFile(path, target, fi.Mode().Perm())
	})
}

// stashScratch moves an existing .fluxrt-work/ out of `dest` before a verbatim
// copy wipes it, and returns a func that moves it back afterward. This is what
// makes the agent's scratch survive a reinstall/republish. Best-effort: if there
// is nothing to stash, or a move fails, the returned func is a safe no-op and the
// install proceeds - the scratch is a convenience, never load-bearing for the
// app itself. The stash lives next to `dest` (same filesystem) so the moves are
// atomic renames, not copies.
func stashScratch(dest string) func() {
	src := filepath.Join(dest, gitrepo.WorkDir)
	if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
		return func() {}
	}
	stash := dest + ".workstash"
	_ = os.RemoveAll(stash)
	if err := os.Rename(src, stash); err != nil {
		return func() {}
	}
	return func() {
		// dest was just recreated by the verbatim copy; put the scratch back.
		back := filepath.Join(dest, gitrepo.WorkDir)
		_ = os.RemoveAll(back)
		if err := os.Rename(stash, back); err != nil {
			_ = os.RemoveAll(stash) // give up cleanly; never leave a dangling stash
		}
	}
}

func copyFile(src, dst string, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return fmt.Errorf("mkdir parent: %w", err)
	}
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open source: %w", err)
	}
	defer in.Close()

	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return fmt.Errorf("create temp: %w", err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return fmt.Errorf("copy bytes: %w", err)
	}
	if err := out.Sync(); err != nil {
		out.Close()
		os.Remove(tmp)
		return fmt.Errorf("fsync: %w", err)
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("close: %w", err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func writeVisibilityMarker(bundleDir, visibility string) error {
	dir := filepath.Join(bundleDir, ".fluxrt")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, "visibility"), []byte(visibility), 0o644)
}

func (m *gormManager) bundleDir(appID string) string {
	return filepath.Join(m.cfg.Root, appID)
}

func (m *gormManager) artifactPath(appID string) string {
	return filepath.Join(m.bundleDir(appID), "app.frc")
}

func validateAppID(id string) error {
	if id == "" || len(id) > 128 {
		return fmt.Errorf("appmgr: app_id must be 1..128 chars, got %d", len(id))
	}
	if strings.Contains(id, "/") || strings.Contains(id, "\\") ||
		strings.Contains(id, "..") || id == "." || id[0] == '.' {
		return fmt.Errorf("appmgr: app_id %q contains forbidden character", id)
	}
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '_' || r == '-' {
			continue
		}
		return fmt.Errorf("appmgr: app_id %q has invalid char %q", id, r)
	}
	return nil
}
