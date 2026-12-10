package server

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/application/blobstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/objstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/objstore/objstoretest"
)

func withURLParams(r *http.Request, kv ...string) *http.Request {
	rc := chi.NewRouteContext()
	for i := 0; i+1 < len(kv); i += 2 {
		rc.URLParams.Add(kv[i], kv[i+1])
	}
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rc))
}

func TestObjects_AFileOfTheBucketIsReadThereNeverThroughTheServer(t *testing.T) {
	h := sarahHarness(t)
	d := h.daemon
	f := objstoretest.New()
	defer f.Close()
	bucket, err := objstore.NewR2(objstore.Config{Endpoint: f.Server.URL, AccessKeyID: "k", SecretAccessKey: "s"}, "fluxrt-media")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	old := blobstore.New(root)
	oldRef, _ := old.Put(context.Background(), "image/jpeg", strings.NewReader("photo kept before the move"))
	d.blobStore = blobstore.New(root).WithRemote(bucket)
	d.appMgr = nil

	photo := bytes.Repeat([]byte{0xff, 0xd8, 0x42}, 4000)
	ref, err := d.blobStore.Put(context.Background(), "image/jpeg", bytes.NewReader(photo))
	if err != nil {
		t.Fatal(err)
	}
	if b, ok := f.Object("fluxrt-media", "m/"+ref.Hash); !ok || !bytes.Equal(b, photo) {
		t.Fatal("the customer's photo is in the private bucket, intact")
	}

	rec := httptest.NewRecorder()
	d.getBlob(rec, withURLParams(httptest.NewRequest(http.MethodGet, "/api/apps/ava/blobs/"+ref.Hash+"?mime=image/jpeg", nil), "app_id", "ava", "hash", ref.Hash))
	if rec.Code != http.StatusFound {
		t.Fatalf("the server answers with the bucket's signed address, not the bytes: %d", rec.Code)
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, f.Server.URL) || !strings.Contains(loc, "X-Amz-Signature=") || bytes.Contains(rec.Body.Bytes(), photo[:30]) {
		t.Fatalf("a short-lived signed address of the bucket: %s", loc)
	}
	res, err := http.Get(loc)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !bytes.Equal(got, photo) || res.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("the address gives the photo with its type: %s", res.Header.Get("Content-Type"))
	}

	rec = httptest.NewRecorder()
	d.getBlob(rec, withURLParams(httptest.NewRequest(http.MethodGet, "/x?mime=image/jpeg", nil), "app_id", "ava", "hash", oldRef.Hash))
	if rec.Code != http.StatusOK || rec.Body.String() != "photo kept before the move" {
		t.Fatalf("a file of before the move is still served from the disk until it is moved: %d", rec.Code)
	}
}
