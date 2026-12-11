package blobstore

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/infrastructure/objstore"
)

// putRemote hashes the blob while it is written to a temporary file (the key is its hash, known only at the end),
// sends it to the object store unless it is already there, and removes the file: nothing stays on the server.
func (s *Store) putRemote(ctx context.Context, mime string, r io.Reader) (sessionstore.BlobRef, error) {
	if err := os.MkdirAll(s.root, 0o700); err != nil {
		return sessionstore.BlobRef{}, fmt.Errorf("blobstore: mkdir root: %w", err)
	}
	tmp, err := os.CreateTemp(s.root, "putting-*.tmp")
	if err != nil {
		return sessionstore.BlobRef{}, fmt.Errorf("blobstore: create tmp: %w", err)
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	h := sha256.New()
	n, err := copyWithCtx(ctx, io.MultiWriter(tmp, h), r)
	if err != nil {
		return sessionstore.BlobRef{}, fmt.Errorf("blobstore: copy: %w", err)
	}
	hash := hex.EncodeToString(h.Sum(nil))
	ref := sessionstore.BlobRef{Hash: hash, Mime: mime, Size: n}
	if _, err := s.remote.Head(ctx, remoteKey(hash)); err == nil {
		return ref, nil
	} else if !errors.Is(err, objstore.ErrNotFound) {
		return sessionstore.BlobRef{}, fmt.Errorf("blobstore: remote: %w", err)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return sessionstore.BlobRef{}, fmt.Errorf("blobstore: rewind: %w", err)
	}
	if err := s.remote.Put(ctx, remoteKey(hash), tmp, n, mime, "private, max-age=31536000, immutable"); err != nil {
		return sessionstore.BlobRef{}, fmt.Errorf("blobstore: remote put: %w", err)
	}
	return ref, nil
}

// SignedURL is a short-lived address the blob is read at straight from the object store, so its bytes never go
// through the server; empty when blobs are on this server's disk, or for a blob of before the move that is still
// only there.
func (s *Store) SignedURL(ctx context.Context, hash, mime, disposition string, ttl time.Duration) string {
	if s.remote == nil || !isValidHash(hash) {
		return ""
	}
	if _, err := s.remote.Head(ctx, remoteKey(hash)); err != nil {
		return ""
	}
	u, err := s.remote.PresignGet(ctx, remoteKey(hash), ttl, objstore.GetAs{ContentType: mime, ContentDisposition: disposition})
	if err != nil {
		return ""
	}
	return u
}

// memCache keeps the small blobs read lately in memory, never on disk: a conversation's photos are read again at
// every turn of it.
type memCache struct {
	mu      sync.Mutex
	max     int64
	maxItem int64
	size    int64
	order   *list.List
	items   map[string]*list.Element
}

type memEntry struct {
	hash string
	data []byte
}

func newMemCache(max, maxItem int64) *memCache {
	return &memCache{max: max, maxItem: maxItem, order: list.New(), items: map[string]*list.Element{}}
}

func (c *memCache) get(hash string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[hash]; ok {
		c.order.MoveToFront(e)
		return e.Value.(*memEntry).data, true
	}
	return nil, false
}

func (c *memCache) put(hash string, data []byte) {
	if int64(len(data)) > c.maxItem {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.items[hash]; ok {
		return
	}
	c.items[hash] = c.order.PushFront(&memEntry{hash: hash, data: data})
	c.size += int64(len(data))
	for c.size > c.max {
		last := c.order.Back()
		if last == nil {
			break
		}
		e := last.Value.(*memEntry)
		c.order.Remove(last)
		delete(c.items, e.hash)
		c.size -= int64(len(e.data))
	}
}

func (c *memCache) drop(hash string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[hash]; ok {
		c.order.Remove(e)
		delete(c.items, hash)
		c.size -= int64(len(e.Value.(*memEntry).data))
	}
}
