package blobstore

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"testing"
)

func BenchmarkPut_1MB(b *testing.B) {
	dir := b.TempDir()
	body := make([]byte, 1<<20)
	_, _ = rand.Read(body)
	s := New(dir)
	ctx := context.Background()

	b.ResetTimer()
	b.SetBytes(int64(len(body)))
	for i := 0; i < b.N; i++ {
		body[0] = byte(i)
		if _, err := s.Put(ctx, "application/octet-stream", bytes.NewReader(body)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPut_Dedup(b *testing.B) {
	dir := b.TempDir()
	body := make([]byte, 1<<20)
	_, _ = rand.Read(body)
	s := New(dir)
	ctx := context.Background()
	if _, err := s.Put(ctx, "application/octet-stream", bytes.NewReader(body)); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	b.SetBytes(int64(len(body)))
	for i := 0; i < b.N; i++ {
		if _, err := s.Put(ctx, "application/octet-stream", bytes.NewReader(body)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGet_1MB(b *testing.B) {
	dir := b.TempDir()
	body := make([]byte, 1<<20)
	_, _ = rand.Read(body)
	s := New(dir)
	ctx := context.Background()
	ref, err := s.Put(ctx, "application/octet-stream", bytes.NewReader(body))
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	b.SetBytes(int64(len(body)))
	for i := 0; i < b.N; i++ {
		rc, err := s.Get(ctx, ref.Hash)
		if err != nil {
			b.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, rc)
		_ = rc.Close()
	}
}
