package kb

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(
		&models.KnowledgeBase{},
		&models.KBGrant{},
		&models.KBDocument{},
		&models.TeamMember{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return New(gdb)
}

func addDoc(t *testing.T, s *Store, kbID, id string, bytes int64) {
	t.Helper()
	doc := &models.KBDocument{
		ID: id, KBID: kbID, Name: id + ".txt", Folder: "/", SourceType: "file",
		Status: "ready", Bytes: bytes, Chunks: 1, AddedBy: "u1",
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := s.db.Create(doc).Error; err != nil {
		t.Fatalf("add doc: %v", err)
	}
}

// Proves the number the quota strip reads (store.Usage) tracks the real state:
// it climbs as documents are indexed and DROPS when one is deleted — i.e.
// deleting a document genuinely frees the workspace's quota.
func TestUsageReflectsDeleteFreesSpace(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	kbRow, err := s.Create(ctx, "u1", UserScope("u1"), "KB", "bge-m3", 1024)
	if err != nil {
		t.Fatalf("create kb: %v", err)
	}

	// Fresh KB: no bytes, no docs, one KB.
	if b, d, k, _ := s.Usage(ctx, "u1"); b != 0 || d != 0 || k != 1 {
		t.Fatalf("fresh: got bytes=%d docs=%d kbs=%d, want 0/0/1", b, d, k)
	}

	addDoc(t, s, kbRow.ID, "doc_a", 100)
	addDoc(t, s, kbRow.ID, "doc_b", 200)
	if b, d, k, _ := s.Usage(ctx, "u1"); b != 300 || d != 2 || k != 1 {
		t.Fatalf("after 2 uploads: got bytes=%d docs=%d kbs=%d, want 300/2/1", b, d, k)
	}

	// Delete one document → space is freed.
	if err := s.db.Delete(&models.KBDocument{}, "id = ?", "doc_b").Error; err != nil {
		t.Fatalf("delete doc: %v", err)
	}
	if b, d, k, _ := s.Usage(ctx, "u1"); b != 100 || d != 1 || k != 1 {
		t.Fatalf("after delete: got bytes=%d docs=%d kbs=%d, want 100/1/1 (space not freed!)", b, d, k)
	}

	// Deleting the whole KB (cascades its documents) drops usage to zero.
	if err := s.Delete(ctx, "u1", kbRow.ID); err != nil {
		t.Fatalf("delete kb: %v", err)
	}
	if b, d, k, _ := s.Usage(ctx, "u1"); b != 0 || d != 0 || k != 0 {
		t.Fatalf("after kb delete: got bytes=%d docs=%d kbs=%d, want 0/0/0", b, d, k)
	}
}

// The runtime resolver an agent's knowledge.search goes through returns ONLY
// the bases (a) explicitly attached to that agent AND (b) owned by a scope the
// caller belongs to — never another agent's base, never another tenant's base,
// even if a stray grant row exists.
func TestGrantedKBsIsolation(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// user A owns kb1 (attached to agent1) and kb2 (attached to agent2 only).
	kb1, _ := s.Create(ctx, "A", UserScope("A"), "A-kb1", "bge-m3", 1024)
	kb2, _ := s.Create(ctx, "A", UserScope("A"), "A-kb2", "bge-m3", 1024)
	if err := s.SetGrants(ctx, "A", kb1.ID, []string{"agent1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetGrants(ctx, "A", kb2.ID, []string{"agent2"}); err != nil {
		t.Fatal(err)
	}

	// user B (other tenant) owns kb3 and — simulating a stray/hostile grant —
	// attaches it to "agent1" too.
	kb3, _ := s.Create(ctx, "B", UserScope("B"), "B-kb3", "bge-m3", 1024)
	if err := s.SetGrants(ctx, "B", kb3.ID, []string{"agent1"}); err != nil {
		t.Fatal(err)
	}

	// A's agent1 resolves to kb1 ONLY: not kb2 (attached to agent2), not kb3
	// (another tenant's base, even though granted to agent1).
	got, err := s.GrantedKBsFull(ctx, "A", "agent1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != kb1.ID {
		ids := make([]string, len(got))
		for i, g := range got {
			ids[i] = g.ID
		}
		t.Fatalf("agent1/userA should reach only kb1, got %v", ids)
	}

	// Same app id run by user B reaches only B's own kb3 — never A's kb1.
	gotB, err := s.GrantedKBsFull(ctx, "B", "agent1")
	if err != nil {
		t.Fatal(err)
	}
	if len(gotB) != 1 || gotB[0].ID != kb3.ID {
		t.Fatalf("agent1/userB should reach only kb3, got %d bases", len(gotB))
	}

	// agent2 for user A reaches only kb2.
	got2, _ := s.GrantedKBsFull(ctx, "A", "agent2")
	if len(got2) != 1 || got2[0].ID != kb2.ID {
		t.Fatalf("agent2/userA should reach only kb2, got %d bases", len(got2))
	}
}

// A user in another workspace never sees or counts someone else's usage.
func TestUsageIsTenantIsolated(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	kbRow, err := s.Create(ctx, "u1", UserScope("u1"), "KB", "bge-m3", 1024)
	if err != nil {
		t.Fatalf("create kb: %v", err)
	}
	addDoc(t, s, kbRow.ID, "doc_a", 500)

	// u1 sees their own usage.
	if b, _, k, _ := s.Usage(ctx, "u1"); b != 500 || k != 1 {
		t.Fatalf("u1: got bytes=%d kbs=%d, want 500/1", b, k)
	}
	// u2 (different workspace, no shared team) sees nothing.
	if b, d, k, _ := s.Usage(ctx, "u2"); b != 0 || d != 0 || k != 0 {
		t.Fatalf("u2 must not see u1's usage, got bytes=%d docs=%d kbs=%d", b, d, k)
	}
}
