package server

import (
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func TestNeighborTitles_ReadTheDiskOnceThenRemembered(t *testing.T) {
	paths := sessionstore.NewPaths(t.TempDir())
	d := &Daemon{sessionPaths: paths}
	for i := 0; i < 30; i++ {
		id := fmt.Sprintf("s%02d", i)
		m := &sessionstore.Meta{SessionID: id, AppID: "notes", UserID: "ana", Title: fmt.Sprintf("Title %02d", i), UpdatedAtNano: int64(1000 + i)}
		if err := sessionstore.WriteMetaAtomic(paths.SessionDir(id), m, false); err != nil {
			t.Fatal(err)
		}
	}
	var reads atomic.Int64
	saved := readSessionMeta
	readSessionMeta = func(path string) (*sessionstore.Meta, error) {
		reads.Add(1)
		return saved(path)
	}
	t.Cleanup(func() { readSessionMeta = saved })

	want := []string{"Title 29", "Title 28", "Title 27", "Title 26", "Title 25", "Title 24", "Title 23", "Title 22", "Title 21", "Title 20"}
	if got := d.neighborTitles("notes", "ana", "new"); !reflect.DeepEqual(got, want) {
		t.Fatalf("first read: %v", got)
	}
	first := reads.Load()
	for i := 0; i < 50; i++ {
		d.neighborTitles("notes", "ana", fmt.Sprintf("new-%d", i))
	}
	if reads.Load() != first {
		t.Fatalf("each new conversation read the disk again: %d reads after the first %d", reads.Load()-first, first)
	}

	d.rememberSessionTitle("notes", "ana", "s30", "Fresh title")
	if got := d.neighborTitles("notes", "ana", "other"); got[0] != "Fresh title" || len(got) != 10 {
		t.Fatalf("a title just given is the newest neighbour: %v", got)
	}
	for _, title := range d.neighborTitles("notes", "ana", "s30") {
		if title == "Fresh title" {
			t.Fatal("a conversation is never its own neighbour")
		}
	}
	if got := d.neighborTitles("notes", "bob", "x"); len(got) != 0 {
		t.Fatalf("another user's titles leaked: %v", got)
	}
}

func TestTitlesOff(t *testing.T) {
	for _, v := range []string{"off", "OFF", " false ", "0", "no"} {
		if !titlesOff(v) {
			t.Errorf("%q turns titles off", v)
		}
	}
	for _, v := range []string{"", "on", "true", "1", "yes"} {
		if titlesOff(v) {
			t.Errorf("%q keeps titles on", v)
		}
	}
}
