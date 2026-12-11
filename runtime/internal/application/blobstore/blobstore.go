package blobstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/infrastructure/objstore"
)

var ErrNotFound = errors.New("blobstore: not found")

type Store struct {
	root string

	mu sync.Mutex

	// remote, when set, is where blobs live (R2's private bucket): root then holds only the file being written,
	// and the blobs an older version of the daemon kept there, read until they are moved.
	remote objstore.Store
	cache  *memCache
}

func New(root string) *Store {
	return &Store{root: root}
}

// WithRemote keeps the blobs in an object store instead of the server's disk.
func (s *Store) WithRemote(remote objstore.Store) *Store {
	s.remote = remote
	s.cache = newMemCache(64<<20, 4<<20)
	return s
}

func remoteKey(hash string) string { return "m/" + hash }

func (s *Store) Put(ctx context.Context, mime string, r io.Reader) (sessionstore.BlobRef, error) {
	if s.remote != nil {
		return s.putRemote(ctx, mime, r)
	}
	if err := os.MkdirAll(s.root, 0o700); err != nil {
		return sessionstore.BlobRef{}, fmt.Errorf("blobstore: mkdir root: %w", err)
	}
	tmp, err := os.CreateTemp(s.root, "putting-*.tmp")
	if err != nil {
		return sessionstore.BlobRef{}, fmt.Errorf("blobstore: create tmp: %w", err)
	}
	tmpPath := tmp.Name()
	kept := false
	defer func() {
		if !kept {
			_ = os.Remove(tmpPath)
		}
	}()

	h := sha256.New()
	mw := io.MultiWriter(tmp, h)
	n, err := copyWithCtx(ctx, mw, r)
	if cerr := tmp.Close(); cerr != nil && err == nil {
		err = cerr
	}
	if err != nil {
		return sessionstore.BlobRef{}, fmt.Errorf("blobstore: copy: %w", err)
	}
	hash := hex.EncodeToString(h.Sum(nil))

	finalDir := s.shardDir(hash)
	finalPath := filepath.Join(finalDir, hash)

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := os.Stat(finalPath); err == nil {
		return sessionstore.BlobRef{Hash: hash, Mime: mime, Size: n}, nil
	}
	if err := os.MkdirAll(finalDir, 0o700); err != nil {
		return sessionstore.BlobRef{}, fmt.Errorf("blobstore: mkdir shard: %w", err)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return sessionstore.BlobRef{}, fmt.Errorf("blobstore: rename: %w", err)
	}
	kept = true
	return sessionstore.BlobRef{Hash: hash, Mime: mime, Size: n}, nil
}

func (s *Store) Get(ctx context.Context, hash string) (io.ReadCloser, error) {
	if !isValidHash(hash) {
		return nil, fmt.Errorf("blobstore: invalid hash %q", hash)
	}
	if s.remote != nil {
		if b, ok := s.cache.get(hash); ok {
			return io.NopCloser(bytes.NewReader(b)), nil
		}
		rc, info, err := s.remote.Get(ctx, remoteKey(hash))
		if err == nil {
			if info.Size > 0 && info.Size <= s.cache.maxItem {
				defer rc.Close()
				b, err := io.ReadAll(rc)
				if err != nil {
					return nil, fmt.Errorf("blobstore: read: %w", err)
				}
				s.cache.put(hash, b)
				return io.NopCloser(bytes.NewReader(b)), nil
			}
			return rc, nil
		}
		if !errors.Is(err, objstore.ErrNotFound) {
			return nil, fmt.Errorf("blobstore: remote: %w", err)
		}
	}
	f, err := os.Open(filepath.Join(s.shardDir(hash), hash))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, hash)
		}
		return nil, fmt.Errorf("blobstore: open: %w", err)
	}
	return f, nil
}

func (s *Store) LoadBlob(ctx context.Context, hash string) ([]byte, error) {
	rc, err := s.Get(ctx, hash)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// Size is the blob's length in bytes.
func (s *Store) Size(ctx context.Context, hash string) (int64, error) {
	if !isValidHash(hash) {
		return 0, fmt.Errorf("blobstore: invalid hash %q", hash)
	}
	if s.remote != nil {
		info, err := s.remote.Head(ctx, remoteKey(hash))
		if err == nil {
			return info.Size, nil
		}
		if !errors.Is(err, objstore.ErrNotFound) {
			return 0, fmt.Errorf("blobstore: remote: %w", err)
		}
	}
	info, err := s.Stat(ctx, hash)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// Stat reads the blob kept on this server's disk only; Size also knows the remote ones.
func (s *Store) Stat(ctx context.Context, hash string) (os.FileInfo, error) {
	if !isValidHash(hash) {
		return nil, fmt.Errorf("blobstore: invalid hash %q", hash)
	}
	info, err := os.Stat(filepath.Join(s.shardDir(hash), hash))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, hash)
		}
		return nil, fmt.Errorf("blobstore: stat: %w", err)
	}
	return info, nil
}

func (s *Store) Exists(hash string) bool {
	if !isValidHash(hash) {
		return false
	}
	if s.remote != nil {
		if _, err := s.remote.Head(context.Background(), remoteKey(hash)); err == nil {
			return true
		}
	}
	_, err := os.Stat(filepath.Join(s.shardDir(hash), hash))
	return err == nil
}

func (s *Store) Delete(ctx context.Context, hash string) error {
	if !isValidHash(hash) {
		return fmt.Errorf("blobstore: invalid hash %q", hash)
	}
	if s.remote != nil {
		s.cache.drop(hash)
		if err := s.remote.Delete(ctx, remoteKey(hash)); err != nil {
			return fmt.Errorf("blobstore: remote delete: %w", err)
		}
	}
	err := os.Remove(filepath.Join(s.shardDir(hash), hash))
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("blobstore: delete: %w", err)
	}
	return nil
}

func (s *Store) shardDir(hash string) string {
	if len(hash) < 4 {
		return s.root
	}
	return filepath.Join(s.root, hash[:2], hash[2:4])
}

func isValidHash(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < 64; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func copyWithCtx(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	const chunk = 32 * 1024
	buf := make([]byte, chunk)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, err := src.Read(buf)
		if n > 0 {
			w, werr := dst.Write(buf[:n])
			total += int64(w)
			if werr != nil {
				return total, werr
			}
			if w != n {
				return total, io.ErrShortWrite
			}
		}
		if err == io.EOF {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
}
