package objstore

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/tidert/tidert/runtime/internal/infrastructure/objstore/objstoretest"
)

func TestCopy_AWholeBucketMovesToOurOwnServersAndBack(t *testing.T) {
	ctx := context.Background()
	f := objstoretest.New()
	defer f.Close()
	r2, err := NewS3(Config{Endpoint: f.Server.URL, AccessKeyID: "k", SecretAccessKey: "s"}, "tide-images")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"p/" + string(bytes.Repeat([]byte("a"), 64)) + ".jpg":            bytes.Repeat([]byte{1}, 3000),
		"p/sizes/" + string(bytes.Repeat([]byte("a"), 64)) + "-320.webp": []byte("width"),
		"m/" + string(bytes.Repeat([]byte("c"), 64)):                     []byte("voice"),
	}
	for k, v := range files {
		if err := r2.Put(ctx, k, bytes.NewReader(v), int64(len(v)), "image/jpeg", "public, max-age=31536000, immutable"); err != nil {
			t.Fatal(err)
		}
	}
	// Our own servers: here a directory; MinIO or Ceph speak the same protocol as R2.
	own := NewDir(t.TempDir())

	dry, err := Copy(ctx, r2, own, "", 4, false)
	if err != nil || dry.Seen != 3 || dry.Copied != 3 {
		t.Fatalf("a dry run counts every object: %+v %v", dry, err)
	}
	if _, err := own.Head(ctx, "m/"+string(bytes.Repeat([]byte("c"), 64))); err == nil {
		t.Fatal("a dry run copies nothing")
	}
	rep, err := Copy(ctx, r2, own, "", 4, true)
	if err != nil || rep.Copied != 3 || len(rep.Failed) != 0 {
		t.Fatalf("%+v %v", rep, err)
	}
	for k, v := range files {
		rc, info, err := own.Get(ctx, k)
		if err != nil {
			t.Fatalf("%s is on our servers: %v", k, err)
		}
		got, _ := io.ReadAll(rc)
		rc.Close()
		if !bytes.Equal(got, v) || info.ContentType != "image/jpeg" || info.CacheControl != "public, max-age=31536000, immutable" {
			t.Fatalf("%s moves byte for byte with its type and cache rule: %+v", k, info)
		}
	}
	if f.Count() != 3 {
		t.Fatal("nothing is deleted from the store it leaves")
	}
	again, err := Copy(ctx, r2, own, "", 4, true)
	if err != nil || again.Copied != 0 || again.Skipped != 3 {
		t.Fatalf("a copy run again copies nothing twice: %+v", again)
	}
	only, err := Copy(ctx, r2, NewDir(t.TempDir()), "m/", 4, true)
	if err != nil || only.Seen != 1 {
		t.Fatalf("a copy can take one part only: %+v", only)
	}

	// And back, the same way.
	back := objstoretest.New()
	defer back.Close()
	other, _ := NewS3(Config{Endpoint: back.Server.URL, AccessKeyID: "k", SecretAccessKey: "s"}, "tide-images")
	if rep, err := Copy(ctx, own, other, "", 4, true); err != nil || rep.Copied != 3 {
		t.Fatalf("from our servers to any S3 store: %+v %v", rep, err)
	}
}

func TestFromEnv_NeutralNamesAndTheR2NamesOfBefore(t *testing.T) {
	for _, k := range []string{"TIDE_OBJECTS_ENDPOINT", "TIDE_R2_ENDPOINT", "TIDE_R2_ACCOUNT_ID", "TIDE_OBJECTS_REGION",
		"TIDE_OBJECTS_ACCESS_KEY_ID", "TIDE_R2_ACCESS_KEY_ID", "TIDE_OBJECTS_SECRET_ACCESS_KEY", "TIDE_R2_SECRET_ACCESS_KEY",
		"TIDE_OBJECTS_PUBLIC_BUCKET", "TIDE_R2_PUBLIC_BUCKET", "TIDE_OBJECTS_PRIVATE_BUCKET", "TIDE_R2_PRIVATE_BUCKET"} {
		t.Setenv(k, "")
	}
	t.Setenv("TIDE_OBJECTS_ENDPOINT", "https://objects.tide.internal")
	t.Setenv("TIDE_OBJECTS_REGION", "us-east-1")
	t.Setenv("TIDE_OBJECTS_ACCESS_KEY_ID", "k")
	t.Setenv("TIDE_OBJECTS_SECRET_ACCESS_KEY", "s")
	t.Setenv("TIDE_OBJECTS_PUBLIC_BUCKET", "images")
	t.Setenv("TIDE_R2_PRIVATE_BUCKET", "media")
	c, ok := FromEnv()
	if !ok || c.Endpoint != "https://objects.tide.internal" || c.Region != "us-east-1" || c.PrivateBucket != "media" {
		t.Fatalf("our own store is configured by its endpoint, the R2 names still read: %+v", c)
	}
}
