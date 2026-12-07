package workdir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Mode string

const (
	ModeNone     Mode = "none"
	ModeAuto     Mode = "auto"
	ModeFixed    Mode = "fixed"
	ModeRequired Mode = "required"
)

func NormalizeMode(s string) Mode {
	switch Mode(strings.TrimSpace(s)) {
	case ModeNone:
		return ModeNone
	case ModeFixed:
		return ModeFixed
	case ModeRequired:
		return ModeRequired
	default:
		return ModeAuto
	}
}

var ErrWorkdirRequired = errors.New("workdir_required")

var ErrWorkdirOutsideUserArea = errors.New("workdir_outside_user_area")

type Request struct {
	Mode        Mode
	FixedPath   string
	UserWorkdir string
	AppID       string
	UserID      string
	SessionID   string
	Home        string
	OwnAreaOnly bool
	Shared      bool
	AdoptFrom   string
}

func Resolve(r Request) (string, error) {
	dir, err := resolve(r)
	if err != nil {
		return "", err
	}
	if err := applyQuota(r.Home, dir); err != nil {
		return "", err
	}
	return dir, nil
}

func resolve(r Request) (string, error) {
	if uw := strings.TrimSpace(r.UserWorkdir); uw != "" {
		if r.OwnAreaOnly {
			if err := checkOwnArea(r, uw); err != nil {
				return "", err
			}
		}
		return validateUserWorkdir(uw)
	}
	switch r.Mode {
	case ModeRequired:
		return "", ErrWorkdirRequired
	case ModeFixed:
		return resolveFixed(r.FixedPath)
	case ModeNone:
		return "", nil
	default:
		if r.Shared {
			return ensureShared(r)
		}
		return ensureManaged(r)
	}
}

func checkOwnArea(r Request, p string) error {
	if !filepath.IsAbs(p) {
		return fmt.Errorf("workdir %q must be an absolute path", p)
	}
	user := safeSeg(r.UserID)
	if user == "" || user == "_" {
		return ErrWorkdirOutsideUserArea
	}
	home := r.Home
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("resolve home: %w", err)
		}
		home = h
	}
	root := canonical(filepath.Join(home, ".fluxrt", "workdirs"))
	rel, err := filepath.Rel(root, canonical(p))
	if err != nil {
		return ErrWorkdirOutsideUserArea
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) < 3 || parts[0] == ".." || parts[0] == "." || parts[0] == "" || parts[1] != user {
		return ErrWorkdirOutsideUserArea
	}
	return nil
}

func validateUserWorkdir(p string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("workdir %q must be an absolute path", p)
	}
	if err := os.MkdirAll(p, 0o755); err != nil {
		return "", fmt.Errorf("workdir %q is not usable: %w", p, err)
	}
	return canonical(p), nil
}

func resolveFixed(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", fmt.Errorf("workdir_mode is fixed but runtime.workdir is empty")
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("fixed workdir %q must be an absolute path", p)
	}
	if err := os.MkdirAll(p, 0o755); err != nil {
		return "", fmt.Errorf("create fixed workdir %q: %w", p, err)
	}
	return canonical(p), nil
}

func managedBase(r Request) (string, error) {
	home := r.Home
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home: %w", err)
		}
		home = h
	}
	return filepath.Join(home, ".fluxrt", "workdirs", safeSeg(r.AppID), safeSeg(r.UserID)), nil
}

const sharedPointer = ".shared-folder"

var sharedMu sync.Mutex

func HasSharedFolder(r Request) bool {
	base, err := managedBase(r)
	if err != nil {
		return false
	}
	_, ok := readSharedPointer(base)
	return ok
}

func readSharedPointer(base string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(base, sharedPointer))
	if err != nil {
		return "", false
	}
	name := strings.TrimSpace(string(b))
	if name == "" || name != safeSeg(name) {
		return "", false
	}
	dir := filepath.Join(base, name)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", false
	}
	return dir, true
}

func ensureShared(r Request) (string, error) {
	base, err := managedBase(r)
	if err != nil {
		return "", err
	}
	sharedMu.Lock()
	defer sharedMu.Unlock()
	if dir, ok := readSharedPointer(base); ok {
		return canonical(dir), nil
	}
	name := "files"
	if from := strings.TrimSpace(r.AdoptFrom); from != "" {
		if info, err := os.Stat(from); err == nil && info.IsDir() && canonical(filepath.Dir(from)) == canonical(base) {
			name = filepath.Base(from)
		}
	}
	dir := filepath.Join(base, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create shared workdir %q: %w", dir, err)
	}
	if err := os.WriteFile(filepath.Join(base, sharedPointer), []byte(name+"\n"), 0o644); err != nil {
		return "", fmt.Errorf("record shared workdir: %w", err)
	}
	return canonical(dir), nil
}

func ensureManaged(r Request) (string, error) {
	base, err := managedBase(r)
	if err != nil {
		return "", err
	}
	seg := safeSeg(r.SessionID)
	dir := filepath.Join(base, seg)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create managed workdir %q: %w", dir, err)
	}
	if fi, err := os.Lstat(dir); err == nil && fi.IsDir() {
		return filepath.Join(canonicalBase(base), seg), nil
	}
	return canonical(dir), nil
}

const canonicalBaseFor = time.Minute

type resolvedBase struct {
	path  string
	until time.Time
}

var canonicalBases sync.Map

func canonicalBase(base string) string {
	now := time.Now()
	if v, ok := canonicalBases.Load(base); ok {
		if rb := v.(resolvedBase); now.Before(rb.until) {
			return rb.path
		}
	}
	real := canonical(base)
	canonicalBases.Store(base, resolvedBase{path: real, until: now.Add(canonicalBaseFor)})
	return real
}

func safeSeg(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "/", "_")
	s = strings.ReplaceAll(s, "\\", "_")
	s = strings.ReplaceAll(s, "..", "_")
	s = strings.Trim(s, ". ")
	if s == "" {
		return "_"
	}
	return s
}
