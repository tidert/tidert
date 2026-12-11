package objstore

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/infrastructure/objstore/objstoretest"
)

func exercise(t *testing.T, s Store) {
	t.Helper()
	ctx := context.Background()
	photo := bytes.Repeat([]byte{0xff, 0xd8, 0x01}, 1000)
	if err := s.Put(ctx, "p/abc", bytes.NewReader(photo), int64(len(photo)), "image/jpeg", "public, max-age=31536000, immutable"); err != nil {
		t.Fatal(err)
	}
	info, err := s.Head(ctx, "p/abc")
	if err != nil || info.Size != int64(len(photo)) || info.ContentType != "image/jpeg" {
		t.Fatalf("head gives the size and type kept: %+v %v", info, err)
	}
	rc, _, err := s.Get(ctx, "p/abc")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(got, photo) {
		t.Fatal("the object comes back byte for byte: an original is never altered")
	}
	if _, err := s.Head(ctx, "p/none"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a missing object is ErrNotFound: %v", err)
	}
	if _, _, err := s.Get(ctx, "p/none"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a missing object is ErrNotFound on read too: %v", err)
	}
	if err := s.Delete(ctx, "p/abc"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Head(ctx, "p/abc"); !errors.Is(err, ErrNotFound) {
		t.Fatal("a deleted object is gone")
	}
	if err := s.Delete(ctx, "p/abc"); err != nil {
		t.Fatal("deleting twice is not an error")
	}
	if err := s.Put(ctx, "../etc/passwd", bytes.NewReader(nil), 0, "", ""); err == nil {
		t.Fatal("a key that escapes is refused")
	}
}

func TestDir_KeepsObjectsExactly(t *testing.T) {
	exercise(t, NewDir(t.TempDir()))
}

func TestR2_KeepsObjectsExactlyAndSignsEveryCall(t *testing.T) {
	f := objstoretest.New()
	defer f.Close()
	s, err := NewR2(Config{Endpoint: f.Server.URL, AccessKeyID: "k", SecretAccessKey: "s"}, "tide-images")
	if err != nil {
		t.Fatal(err)
	}
	exercise(t, s)
	if f.Signed == 0 {
		t.Fatal("every call to R2 is signed")
	}
	if _, ok := f.Object("tide-images", "p/abc"); ok {
		t.Fatal("the deleted object left the bucket")
	}

	put, headers, err := s.PresignPut(context.Background(), "p/direct", "image/jpeg", 5, 10*time.Minute)
	if err != nil || headers["Content-Type"] != "image/jpeg" {
		t.Fatalf("a signed upload address: %v %v", put, err)
	}
	u, _ := url.Parse(put)
	if u.Query().Get("X-Amz-Signature") == "" || u.Query().Get("X-Amz-Expires") != "600" || !strings.HasSuffix(u.Path, "/tide-images/p/direct") {
		t.Fatalf("the upload address is signed, short-lived and names the bucket and key: %s", put)
	}
	req, _ := http.NewRequest(http.MethodPut, put, strings.NewReader("hello"))
	req.Header.Set("Content-Type", "image/jpeg")
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("a phone sends the file straight to the bucket: %v %v", res, err)
	}
	if b, _ := f.Object("tide-images", "p/direct"); string(b) != "hello" {
		t.Fatal("the direct upload landed in the bucket")
	}
	get, err := s.PresignGet(context.Background(), "p/direct", time.Minute, GetAs{ContentType: "image/jpeg", ContentDisposition: "inline"})
	if err != nil || !strings.Contains(get, "X-Amz-Signature=") || !strings.Contains(get, "response-content-type=image%2Fjpeg") {
		t.Fatalf("a private object is read through a signed address: %v %v", get, err)
	}
}

func TestOpen_LocalWithoutR2(t *testing.T) {
	for _, k := range []string{"TIDE_R2_ACCOUNT_ID", "TIDE_R2_ACCESS_KEY_ID", "TIDE_R2_SECRET_ACCESS_KEY", "TIDE_R2_PUBLIC_BUCKET", "TIDE_R2_PRIVATE_BUCKET", "TIDE_R2_ENDPOINT"} {
		t.Setenv(k, "")
	}
	b, err := Open(t.TempDir())
	if err != nil || b.Public.Remote() || b.Private.Remote() {
		t.Fatalf("without R2, two local directories: %v", err)
	}
	t.Setenv("TIDE_R2_ACCOUNT_ID", "acc")
	t.Setenv("TIDE_R2_ACCESS_KEY_ID", "k")
	t.Setenv("TIDE_R2_SECRET_ACCESS_KEY", "s")
	t.Setenv("TIDE_R2_PUBLIC_BUCKET", "tide-images")
	t.Setenv("TIDE_R2_PRIVATE_BUCKET", "tide-media")
	t.Setenv("TIDE_IMAGES_PUBLIC_URL", "https://img.tidert.dev/")
	b, err = Open(t.TempDir())
	if err != nil || !b.Public.Remote() || !b.Private.Remote() || b.PublicURL != "https://img.tidert.dev" {
		t.Fatalf("with R2 configured, both buckets are remote: %+v %v", b, err)
	}
}
