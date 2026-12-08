package safego_test

import (
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
)

type seenPanic struct {
	name string
	rec  any
}

func TestGo_PanicNeverEscapes(t *testing.T) {
	got := make(chan seenPanic, 1)
	safego.Reporter = func(name string, rec any, _ []byte) { got <- seenPanic{name, rec} }
	t.Cleanup(func() { safego.Reporter = nil })

	safego.Go("boom", func() { panic("kaboom") })

	select {
	case s := <-got:
		if s.name != "boom" || s.rec != "kaboom" {
			t.Fatalf("recovered %+v, want {boom kaboom}", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("panic was not recovered within 2s (did it escape and crash a goroutine?)")
	}
}

func TestReport_ShapesAResult(t *testing.T) {
	got := func() (msg string) {
		defer func() {
			if r := recover(); r != nil {
				msg = safego.Report("unit", r)
			}
		}()
		panic("bad index")
	}()
	if !strings.Contains(got, "panic recovered") || !strings.Contains(got, "bad index") {
		t.Fatalf("Report message = %q", got)
	}
}
