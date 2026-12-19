package sessionstore

import (
	"path/filepath"
	"testing"
)

func TestMetaPassthrough(t *testing.T) {
	s := &SessionState{SessionID: "sess1"}
	Apply(s, &Event{
		Type:      EventSessionStarted,
		SessionID: "sess1",
		Meta:      &MetaPayload{EntryAgent: "vip", ContextExtra: "Answer tersely."},
	})
	if s.EntryAgent != "vip" || s.ContextExtra != "Answer tersely." {
		t.Fatalf("projection lost fields: %q / %q", s.EntryAgent, s.ContextExtra)
	}

	snap := s.Snapshot()
	if snap.EntryAgent != "vip" || snap.ContextExtra != "Answer tersely." {
		t.Fatalf("snapshot lost fields: %+v", snap)
	}

	fresh := &SessionState{}
	hydrateFromSnapshot(fresh, &snap)
	if fresh.EntryAgent != "vip" || fresh.ContextExtra != "Answer tersely." {
		t.Fatalf("restore lost fields: %q / %q", fresh.EntryAgent, fresh.ContextExtra)
	}

	for _, format := range []SnapshotFormat{SnapshotJSON, SnapshotBinary} {
		dir := t.TempDir()
		if _, err := WriteSnapshotAtomic(dir, snap, format, false); err != nil {
			t.Fatalf("write (%d): %v", format, err)
		}
		got, _, err := ReadSnapshot(dir)
		if err != nil || got == nil {
			t.Fatalf("read (%d): %v", format, err)
		}
		if got.EntryAgent != "vip" || got.ContextExtra != "Answer tersely." {
			t.Fatalf("disk round-trip (%d) lost fields: %+v", format, got)
		}
	}
}

func TestMetaPassthrough_AbsentByDefault(t *testing.T) {
	s := &SessionState{SessionID: "s2"}
	Apply(s, &Event{Type: EventSessionStarted, SessionID: "s2", Meta: &MetaPayload{Title: "Chat"}})
	if s.EntryAgent != "" || s.ContextExtra != "" {
		t.Fatalf("ordinary session must have empty passthrough: %q / %q", s.EntryAgent, s.ContextExtra)
	}
}

func TestReadMetaCached_TracksAtomicUpdatesAndDeletions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, metaFilename)

	if err := WriteMetaAtomic(dir, &Meta{SessionID: "s1", AppID: "code", UserID: "u1", FirstSeq: 1, Title: "First"}, false); err != nil {
		t.Fatalf("WriteMetaAtomic: %v", err)
	}
	m1, err := ReadMetaCached(path)
	if err != nil || m1 == nil || m1.Title != "First" {
		t.Fatalf("ReadMetaCached #1 = %+v, err=%v", m1, err)
	}

	// Mutating the returned copy must never poison the cache.
	m1.Title = "MutatedCallerCopy"
	m1Again, err := ReadMetaCached(path)
	if err != nil || m1Again == nil || m1Again.Title != "First" {
		t.Fatalf("ReadMetaCached cache poisoned: %+v, err=%v", m1Again, err)
	}

	// Atomic update must immediately refresh the cached entry.
	if err := WriteMetaAtomic(dir, &Meta{SessionID: "s1", AppID: "code", UserID: "u1", FirstSeq: 1, LastSeq: 9, Title: "Updated title"}, false); err != nil {
		t.Fatalf("WriteMetaAtomic #2: %v", err)
	}
	m2, err := ReadMetaCached(path)
	if err != nil || m2 == nil || m2.Title != "Updated title" || m2.LastSeq != 9 {
		t.Fatalf("ReadMetaCached #2 = %+v, err=%v", m2, err)
	}
}

func BenchmarkReadMeta_Uncached(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, metaFilename)
	_ = WriteMetaAtomic(dir, &Meta{SessionID: "s1", AppID: "code", UserID: "u1", FirstSeq: 1, LastSeq: 42, Title: "Fix offline retry bar", Preview: "chercher partout dans le daemon"}, false)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = ReadMeta(path)
	}
}

func BenchmarkReadMeta_Cached(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, metaFilename)
	_ = WriteMetaAtomic(dir, &Meta{SessionID: "s1", AppID: "code", UserID: "u1", FirstSeq: 1, LastSeq: 42, Title: "Fix offline retry bar", Preview: "chercher partout dans le daemon"}, false)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = ReadMetaCached(path)
	}
}
