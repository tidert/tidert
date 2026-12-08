package appmgr

import (
	"testing"
	"time"
)

func TestMetaCache_ABurstReadsTheDatabaseOnceAndAChangeIsSeenAtOnce(t *testing.T) {
	m := &gormManager{}
	m.metaCache.Store("a1", cachedAppMeta{meta: App{AppID: "a1", Name: "Before", Modes: []AppMode{{ID: "chat"}}}, at: time.Now()})
	got, err := m.GetApp(t.Context(), "a1")
	if err != nil || got.Name != "Before" {
		t.Fatalf("a fresh cache entry is served without the database: %+v %v", got, err)
	}
	got.Modes[0].ID = "mutated"
	again, _ := m.GetApp(t.Context(), "a1")
	if again.Modes[0].ID != "chat" {
		t.Fatal("a caller changing its copy never changes what the next caller gets")
	}
	m.snap.Store(&snapshot{apps: map[string]*RuntimeApp{}})
	m.swapSnapshot("a1", nil)
	if _, ok := m.metaCache.Load("a1"); ok {
		t.Fatal("any change to the app drops its cached copy")
	}
}
