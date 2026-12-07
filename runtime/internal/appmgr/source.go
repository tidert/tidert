package appmgr

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type sourceKind int

const (
	sourceLocal sourceKind = iota
	sourceHub
	sourceBuiltin
	sourceLocalFile
)

func (k sourceKind) String() string {
	switch k {
	case sourceLocal:
		return "local"
	case sourceHub:
		return "hub"
	case sourceBuiltin:
		return "builtin"
	case sourceLocalFile:
		return "local_file"
	default:
		return "unknown"
	}
}

type fetchInfo struct {
	kind    sourceKind
	source  string
	cleanup func()
}

func (m *gormManager) fetchSource(ctx context.Context, source, userJWT string) (string, fetchInfo, error) {
	info := fetchInfo{source: source, cleanup: func() {}}
	if source == "" {
		return "", info, fmt.Errorf("%w: empty source", ErrBadSource)
	}

	switch {
	case strings.HasPrefix(source, "hub://"):
		info.kind = sourceHub
		dir, err := m.fetchHub(ctx, source, userJWT)
		if err != nil {
			return "", info, err
		}
		info.cleanup = func() { _ = os.RemoveAll(dir) }
		return dir, info, nil

	case strings.HasPrefix(source, "builtin://"):
		info.kind = sourceBuiltin
		dir, err := m.fetchBuiltin(strings.TrimPrefix(source, "builtin://"))
		if err != nil {
			return "", info, err
		}
		info.cleanup = func() { _ = os.RemoveAll(dir) }
		return dir, info, nil

	default:
		st, err := os.Stat(source)
		if err != nil {
			return "", info, fmt.Errorf("%w: stat %q: %v", ErrBadSource, source, err)
		}
		if st.IsDir() {
			info.kind = sourceLocal
			return source, info, nil
		}
		// A bare app.yaml with no bundle around it - every single-file
		// tutorial app (`fluxrt install my-app.yaml`) is this shape. Wrap
		// it in a throwaway dir named "app.yaml" expects, the same
		// temp-dir-with-cleanup lifecycle hub:// and builtin:// already use,
		// so it never has to satisfy sourceLocal's "dir name == app_id"
		// convention (a real bundle directory still does - see below).
		ext := strings.ToLower(filepath.Ext(source))
		if ext != ".yaml" && ext != ".yml" {
			return "", info, fmt.Errorf("%w: not a directory: %q", ErrBadSource, source)
		}
		dir, ferr := wrapSingleFileSource(source)
		if ferr != nil {
			return "", info, fmt.Errorf("%w: %v", ErrBadSource, ferr)
		}
		info.kind = sourceLocalFile
		info.cleanup = func() { _ = os.RemoveAll(dir) }
		return dir, info, nil
	}
}

// wrapSingleFileSource copies a standalone YAML file into a fresh temp
// directory as app.yaml, so the rest of the install pipeline (which always
// compiles a directory) can treat it like any other bundle. Only meant for
// apps with no sibling bundle files (prompts/, skills/, assets/, ...) - an
// app that needs those must be installed by pointing source at its bundle
// directory instead, same as today.
func wrapSingleFileSource(path string) (string, error) {
	src, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer src.Close()

	dir, err := os.MkdirTemp("", "fluxrt-install-file-*")
	if err != nil {
		return "", err
	}
	dst, err := os.Create(filepath.Join(dir, "app.yaml"))
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	defer dst.Close()
	if _, err := io.Copy(dst, src); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}
