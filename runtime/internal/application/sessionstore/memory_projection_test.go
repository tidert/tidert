package sessionstore

import (
	"fmt"
	"testing"
)

func TestProjection_FactDedup(t *testing.T) {
	s := NewSessionState("s1")
	add := func(fact string) {
		Apply(s, &Event{Type: EventMemoryFactAdded, SessionID: "s1", Memory: &MemoryPayload{Fact: fact}})
	}
	add("Test command: go test ./...")
	add("test command: GO TEST ./...")
	add("  Test command: go test ./...  ")
	add("Bug is in auth/validate.go:42")

	snap := s.Snapshot()
	if len(snap.Facts) != 2 {
		t.Fatalf("dedup failed: got %d facts, want 2 : %v", len(snap.Facts), snap.Facts)
	}
}

func TestProjection_FactCap(t *testing.T) {
	s := NewSessionState("s1")
	for i := 0; i < maxKeyFacts+50; i++ {
		Apply(s, &Event{Type: EventMemoryFactAdded, SessionID: "s1",
			Memory: &MemoryPayload{Fact: fmt.Sprintf("fact number %d", i)}})
	}
	snap := s.Snapshot()
	if len(snap.Facts) != maxKeyFacts {
		t.Fatalf("cap failed: got %d facts, want %d", len(snap.Facts), maxKeyFacts)
	}
	if snap.Facts[0] != fmt.Sprintf("fact number %d", 50) {
		t.Errorf("oldest fact not evicted: first=%q", snap.Facts[0])
	}
	if snap.Facts[len(snap.Facts)-1] != fmt.Sprintf("fact number %d", maxKeyFacts+49) {
		t.Errorf("newest fact missing: last=%q", snap.Facts[len(snap.Facts)-1])
	}
}

func TestProjection_AutoWorkLogNeverEvictsDurableKeyFacts(t *testing.T) {
	s := NewSessionState("s-durable")
	for i := 0; i < 25; i++ {
		Apply(s, &Event{
			Type:      EventMemoryFactAdded,
			SessionID: "s-durable",
			Memory:    &MemoryPayload{Fact: fmt.Sprintf("Foundational user constraint #%d: port=%d", i, 8000+i)},
		})
	}
	for i := 0; i < 500; i++ {
		Apply(s, &Event{
			Type:      EventMemoryFactAdded,
			SessionID: "s-durable",
			Memory:    &MemoryPayload{Fact: fmt.Sprintf("[edited src/module_%d.ts]", i)},
		})
	}
	snap := s.Snapshot()
	autoCount, keyCount := 0, 0
	for _, f := range snap.Facts {
		if isAutoWorkLogFact(f) {
			autoCount++
		} else {
			keyCount++
		}
	}
	if keyCount != 25 {
		t.Fatalf("durable key facts evicted by auto work-log flood: got %d key facts, want all 25", keyCount)
	}
	if autoCount != maxAutoFacts {
		t.Fatalf("auto work-log cap = %d, want %d", autoCount, maxAutoFacts)
	}
	if snap.Facts[0] != "Foundational user constraint #0: port=8000" {
		t.Fatalf("first foundational key fact lost: got %q", snap.Facts[0])
	}
}
