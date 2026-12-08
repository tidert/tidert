package blobstore

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/objstore"
)

func TestRemote_NothingStaysOnTheServerAndOldBlobsStillRead(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	// A blob kept on disk by the daemon before the move to the object store.
	old := New(root)
	oldRef, err := old.Put(ctx, "image/jpeg", strings.NewReader("an older photo"))
	if err != nil {
		t.Fatal(err)
	}

	bucket := objstore.NewDir(t.TempDir())
	s := New(root).WithRemote(bucket)
	photo := bytes.Repeat([]byte("photo of a red dress "), 500)
	ref, err := s.Put(ctx, "image/jpeg", bytes.NewReader(photo))
	if err != nil {
		t.Fatal(err)
	}
	if ref.Size != int64(len(photo)) || len(ref.Hash) != 64 {
		t.Fatalf("the reference names the blob by its hash and size: %+v", ref)
	}
	if _, err := os.Stat(filepath.Join(s.shardDir(ref.Hash), ref.Hash)); !os.IsNotExist(err) {
		t.Fatal("a new blob is never kept on the server's disk")
	}
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "putting-") {
			t.Fatal("no temporary file is left behind")
		}
	}
	if info, err := bucket.Head(ctx, "m/"+ref.Hash); err != nil || info.Size != int64(len(photo)) || info.ContentType != "image/jpeg" {
		t.Fatalf("the blob is in the bucket: %+v %v", info, err)
	}

	got, err := s.LoadBlob(ctx, ref.Hash)
	if err != nil || !bytes.Equal(got, photo) {
		t.Fatal("the blob comes back from the bucket byte for byte")
	}
	if n, err := s.Size(ctx, ref.Hash); err != nil || n != int64(len(photo)) {
		t.Fatalf("its size is known from the bucket: %d %v", n, err)
	}
	if !s.Exists(ref.Hash) {
		t.Fatal("it exists")
	}

	// Read again after the bucket lost it: the memory cache answers, never a disk.
	_ = bucket.Delete(ctx, "m/"+ref.Hash)
	if got, _ := s.LoadBlob(ctx, ref.Hash); !bytes.Equal(got, photo) {
		t.Fatal("a blob read lately is served from memory")
	}

	rc, err := s.Get(ctx, oldRef.Hash)
	if err != nil {
		t.Fatalf("a blob of before the move is still read from the disk: %v", err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "an older photo" {
		t.Fatal("the old blob is intact")
	}

	again, err := s.Put(ctx, "image/jpeg", bytes.NewReader(photo))
	if err != nil || again.Hash != ref.Hash {
		t.Fatal("the same file sent twice is the same blob")
	}
	if err := s.Delete(ctx, ref.Hash); err != nil {
		t.Fatal(err)
	}
	if _, err := bucket.Head(ctx, "m/"+ref.Hash); err == nil {
		t.Fatal("a deleted blob leaves the bucket")
	}
	if b, _ := s.LoadBlob(ctx, ref.Hash); b != nil {
		t.Fatal("and the memory")
	}
}

func TestMemCache_StaysWithinItsSize(t *testing.T) {
	c := newMemCache(100, 60)
	c.put("a", make([]byte, 50))
	c.put("b", make([]byte, 50))
	c.put("c", make([]byte, 50))
	if _, ok := c.get("a"); ok {
		t.Fatal("the oldest goes first")
	}
	if c.size > 100 {
		t.Fatalf("never above its size: %d", c.size)
	}
	c.put("big", make([]byte, 70))
	if _, ok := c.get("big"); ok {
		t.Fatal("a blob too big is not cached")
	}
}
