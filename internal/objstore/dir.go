package objstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Dir is a bucket kept in a local directory: for development and tests only, production uses R2.
type Dir struct{ root string }

func NewDir(root string) *Dir { return &Dir{root: root} }

func (d *Dir) Remote() bool { return false }

func (d *Dir) path(key string) (string, error) {
	if !ValidKey(key) {
		return "", fmt.Errorf("objstore: invalid key %q", key)
	}
	return filepath.Join(d.root, filepath.FromSlash(key)), nil
}

func (d *Dir) Put(ctx context.Context, key string, r io.Reader, _ int64, contentType, cacheControl string) error {
	p, err := d.path(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".put-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, r); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	meta, _ := json.Marshal(Info{ContentType: contentType, CacheControl: cacheControl})
	_ = os.WriteFile(p+".meta", meta, 0o644)
	return os.Rename(tmp.Name(), p)
}

func (d *Dir) Head(_ context.Context, key string) (Info, error) {
	p, err := d.path(key)
	if err != nil {
		return Info{}, err
	}
	st, err := os.Stat(p)
	if errors.Is(err, os.ErrNotExist) {
		return Info{}, ErrNotFound
	}
	if err != nil {
		return Info{}, err
	}
	info := Info{Size: st.Size()}
	if raw, err := os.ReadFile(p + ".meta"); err == nil {
		var m Info
		if json.Unmarshal(raw, &m) == nil {
			info.ContentType, info.CacheControl = m.ContentType, m.CacheControl
		}
	}
	return info, nil
}

func (d *Dir) Get(ctx context.Context, key string) (io.ReadCloser, Info, error) {
	info, err := d.Head(ctx, key)
	if err != nil {
		return nil, Info{}, err
	}
	p, _ := d.path(key)
	f, err := os.Open(p)
	if err != nil {
		return nil, Info{}, err
	}
	return f, info, nil
}

func (d *Dir) Delete(_ context.Context, key string) error {
	p, err := d.path(key)
	if err != nil {
		return err
	}
	_ = os.Remove(p + ".meta")
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (d *Dir) List(ctx context.Context, prefix string, fn func(key string, size int64) error) error {
	var keys []string
	sizes := map[string]int64{}
	err := filepath.WalkDir(d.root, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		name := e.Name()
		if e.IsDir() || strings.HasSuffix(name, ".meta") || strings.HasPrefix(name, ".put-") {
			return nil
		}
		rel, err := filepath.Rel(d.root, path)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		if !strings.HasPrefix(key, prefix) {
			return nil
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		keys = append(keys, key)
		sizes[key] = info.Size()
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := fn(k, sizes[k]); err != nil {
			return err
		}
	}
	return nil
}

// A directory has no address of its own: the daemon serves its objects and takes uploads itself.
func (d *Dir) PresignPut(context.Context, string, string, int64, time.Duration) (string, map[string]string, error) {
	return "", nil, nil
}

func (d *Dir) PresignGet(context.Context, string, time.Duration, GetAs) (string, error) {
	return "", nil
}
