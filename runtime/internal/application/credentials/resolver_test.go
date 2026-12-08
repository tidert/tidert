package credentials

import (
	"context"
	"testing"
)

func TestResolver_LookupCacheInvalidateIsolation(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	r := NewResolver(s)

	if _, _, ok := r.Lookup(ctx, "u", "openai"); ok {
		t.Fatal("expected miss for an absent provider")
	}

	if _, err := s.Create(ctx, "u", CreateInput{
		ProviderName: "openai",
		Fields:       map[string]string{"api_key": "sk-live-123456789"},
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, _, ok := r.Lookup(ctx, "u", "openai"); ok {
		t.Fatal("expected stale miss before Invalidate")
	}

	r.Invalidate("u")
	key, _, ok := r.Lookup(ctx, "u", "openai")
	if !ok || key != "sk-live-123456789" {
		t.Fatalf("after invalidate: ok=%v key=%q", ok, key)
	}

	if _, err := s.Create(ctx, "u", CreateInput{
		ProviderName: "custom_llm",
		Fields:       map[string]string{"api_key": "k-abcdefghij", "base_url": "https://api.x/v1"},
	}); err != nil {
		t.Fatalf("create2: %v", err)
	}
	r.Invalidate("u")
	k, b, ok := r.Lookup(ctx, "u", "custom_llm")
	if !ok || k != "k-abcdefghij" || b != "https://api.x/v1" {
		t.Fatalf("custom: ok=%v k=%q b=%q", ok, k, b)
	}

	if _, err := s.Create(ctx, "u", CreateInput{
		ProviderName: "postgres",
		ProviderType: "connection_string",
		Fields:       map[string]string{"connection_string": "postgres://x:y@h/d"},
	}); err != nil {
		t.Fatalf("create3: %v", err)
	}
	r.Invalidate("u")
	if _, _, ok := r.Lookup(ctx, "u", "postgres"); ok {
		t.Fatal("connection_string should not resolve as an api key")
	}

	if _, _, ok := r.Lookup(ctx, "other", "openai"); ok {
		t.Fatal("cross-user cache leak")
	}

	var nilR *Resolver
	if _, _, ok := nilR.Lookup(ctx, "u", "openai"); ok {
		t.Fatal("nil resolver must return ok=false")
	}
	nilR.Invalidate("u")
}

func TestResolver_LookupByID_NoCrossCredentialCollision(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	r := NewResolver(s)

	credA, err := s.Create(ctx, "bob", CreateInput{
		ProviderName: "telegram",
		Fields:       map[string]string{"api_key": "bot-token-app-a"},
	})
	if err != nil {
		t.Fatalf("create A: %v", err)
	}
	credB, err := s.Create(ctx, "bob", CreateInput{
		ProviderName: "telegram",
		Fields:       map[string]string{"api_key": "bot-token-app-b"},
	})
	if err != nil {
		t.Fatalf("create B: %v", err)
	}

	keyA, _, ok := r.LookupByID(ctx, "bob", credA.ID)
	if !ok || keyA != "bot-token-app-a" {
		t.Fatalf("LookupByID A: ok=%v key=%q", ok, keyA)
	}
	keyB, _, ok := r.LookupByID(ctx, "bob", credB.ID)
	if !ok || keyB != "bot-token-app-b" {
		t.Fatalf("LookupByID B: ok=%v key=%q", ok, keyB)
	}
	if keyA == keyB {
		t.Fatal("two distinct credentials for the same provider must not collide")
	}

	if _, _, ok := r.LookupByID(ctx, "eve", credA.ID); ok {
		t.Fatal("a different user must not resolve someone else's credential id")
	}
	if _, _, ok := r.LookupByID(ctx, "bob", "nonexistent"); ok {
		t.Fatal("an unknown credential id must miss")
	}
}

func TestResolver_InvalidateDuringLookupPreventsStaleCacheWrite(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	r := NewResolver(s)

	r.mu.RLock()
	genBefore := r.gen["u"]
	r.mu.RUnlock()

	r.Invalidate("u")

	r.mu.Lock()
	if r.gen["u"] == genBefore {
		t.Fatal("generation must have advanced after Invalidate")
	}
	if r.cache["u"] == nil {
		r.cache["u"] = map[string]resolved{}
	}
	r.cache["u"]["openai"] = resolved{}
	if r.gen["u"] != genBefore {
		delete(r.cache["u"], "openai")
	}
	r.mu.Unlock()

	if _, err := s.Create(ctx, "u", CreateInput{
		ProviderName: "openai",
		Fields:       map[string]string{"api_key": "sk-live-123456789"},
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	r.Invalidate("u")

	key, _, ok := r.Lookup(ctx, "u", "openai")
	if !ok || key != "sk-live-123456789" {
		t.Fatalf("a stale write racing Invalidate must not stick forever: ok=%v key=%q", ok, key)
	}
}
