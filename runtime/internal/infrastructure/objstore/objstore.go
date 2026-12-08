// Package objstore keeps files out of the servers: in production every image and every customer file lives in an
// object store, so any number of machines read and write the same files and none keeps them on its disk. It speaks
// the S3 protocol only, nothing proper to one vendor: Cloudflare R2 today, our own machines tomorrow (MinIO, Ceph,
// SeaweedFS...) by changing the endpoint, the files copied bucket to bucket with Copy. Without a configured store
// (development, tests) a directory stands in, behind the same interface.
package objstore

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"
)

// ErrNotFound is returned for a key the store does not hold.
var ErrNotFound = errors.New("objstore: not found")

// Info is what the store knows of an object.
type Info struct {
	Size         int64
	ContentType  string
	CacheControl string
}

// Store is one bucket.
type Store interface {
	// Put writes the object; size is its length in bytes (-1 when unknown).
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType, cacheControl string) error
	Get(ctx context.Context, key string) (io.ReadCloser, Info, error)
	Head(ctx context.Context, key string) (Info, error)
	Delete(ctx context.Context, key string) error
	// PresignPut gives a short-lived address a client sends the object to directly, with the headers it must send.
	PresignPut(ctx context.Context, key, contentType string, size int64, ttl time.Duration) (string, map[string]string, error)
	// PresignGet gives a short-lived address to read a private object, served with the type and disposition given.
	PresignGet(ctx context.Context, key string, ttl time.Duration, as GetAs) (string, error)
	// Remote tells a real object store from the local directory.
	Remote() bool
	// List hands every key under prefix to fn, in key order, with its size; fn returning an error stops it.
	List(ctx context.Context, prefix string, fn func(key string, size int64) error) error
}

// GetAs is how a signed read is served: its content type and disposition (inline or attachment, with a file name).
type GetAs struct {
	ContentType        string
	ContentDisposition string
}

// Config names an S3-compatible store and its two buckets.
type Config struct {
	// Endpoint is the store's address: https://<account>.r2.cloudflarestorage.com for R2 (made from AccountID when
	// empty), our own MinIO or Ceph tomorrow.
	Endpoint        string
	AccountID       string
	Region          string
	AccessKeyID     string
	SecretAccessKey string
	PublicBucket    string
	PrivateBucket   string
	// DataBucket keeps the archive of the conversations (a backup, and the raw material of training): private.
	DataBucket string
	// PublicURL is the address the public bucket is served at, on a domain of the operator (e.g. https://img.example.com): a CDN
	// in front of it today, our own servers tomorrow, the addresses already sent never change.
	PublicURL string
}

func env(names ...string) string {
	for _, n := range names {
		if v := strings.TrimSpace(os.Getenv(n)); v != "" {
			return v
		}
	}
	return ""
}

// FromEnv reads the configuration (FLUXRT_OBJECTS_*, the FLUXRT_R2_* names of before also read); ok is false
// when no store is configured.
func FromEnv() (Config, bool) {
	c := Config{
		Endpoint:        env("FLUXRT_OBJECTS_ENDPOINT", "FLUXRT_R2_ENDPOINT"),
		AccountID:       env("FLUXRT_R2_ACCOUNT_ID"),
		Region:          env("FLUXRT_OBJECTS_REGION"),
		AccessKeyID:     env("FLUXRT_OBJECTS_ACCESS_KEY_ID", "FLUXRT_R2_ACCESS_KEY_ID"),
		SecretAccessKey: env("FLUXRT_OBJECTS_SECRET_ACCESS_KEY", "FLUXRT_R2_SECRET_ACCESS_KEY"),
		PublicBucket:    env("FLUXRT_OBJECTS_PUBLIC_BUCKET", "FLUXRT_R2_PUBLIC_BUCKET"),
		PrivateBucket:   env("FLUXRT_OBJECTS_PRIVATE_BUCKET", "FLUXRT_R2_PRIVATE_BUCKET"),
		PublicURL:       strings.TrimRight(env("FLUXRT_IMAGES_PUBLIC_URL"), "/"),
		DataBucket:      env("FLUXRT_OBJECTS_DATA_BUCKET"),
	}
	if c.DataBucket == "" {
		c.DataBucket = "fluxrt-data"
	}
	ok := (c.AccountID != "" || c.Endpoint != "") && c.AccessKeyID != "" && c.SecretAccessKey != "" && c.PublicBucket != "" && c.PrivateBucket != ""
	return c, ok
}

// Buckets are the two stores FluxRT uses.
type Buckets struct {
	Public  Store
	Private Store
	Data    Store
	// PublicURL is where the public bucket's objects are read; empty in local mode (the daemon serves them).
	PublicURL string
}

// Open gives the configured store, else two local directories under root.
func Open(root string) (Buckets, error) {
	if c, ok := FromEnv(); ok {
		pub, err := NewS3(c, c.PublicBucket)
		if err != nil {
			return Buckets{}, err
		}
		priv, err := NewS3(c, c.PrivateBucket)
		if err != nil {
			return Buckets{}, err
		}
		data, err := NewS3(c, c.DataBucket)
		if err != nil {
			return Buckets{}, err
		}
		return Buckets{Public: pub, Private: priv, Data: data, PublicURL: c.PublicURL}, nil
	}
	return Buckets{Public: NewDir(root + "/public"), Private: NewDir(root + "/private"), Data: NewDir(root + "/data")}, nil
}

// ValidKey refuses keys that could escape a directory or that a bucket would not hold the same way.
func ValidKey(key string) bool {
	if key == "" || len(key) > 512 || strings.HasPrefix(key, "/") || strings.Contains(key, "\\") {
		return false
	}
	for _, part := range strings.Split(key, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}
