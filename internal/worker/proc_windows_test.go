//go:build windows

package worker

import "testing"

func TestKillOnCloseJob_CreatesWithKillFlag(t *testing.T) {
	h, err := killOnCloseJob()
	if err != nil {
		t.Fatalf("killOnCloseJob: %v", err)
	}
	if h == 0 {
		t.Fatal("killOnCloseJob returned a nil handle")
	}
	h2, err := killOnCloseJob()
	if err != nil || h2 != h {
		t.Fatalf("job not stable across calls: h=%v h2=%v err=%v", h, h2, err)
	}
}

func TestTrackChild_NilSafe(t *testing.T) {
	trackChild(nil)
}
