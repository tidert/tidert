package diskguard

import "testing"

func TestDisabledAlwaysHasSpace(t *testing.T) {
	g := &Guard{} // min-free 0 = disabled
	if !g.HasSpace(1 << 40) {
		t.Fatal("disabled guard must always report space")
	}
	if !g.HasSpace(0) {
		t.Fatal("disabled guard must always report space for 0")
	}
}

func TestNilGuardHasSpace(t *testing.T) {
	var g *Guard
	if !g.HasSpace(123) {
		t.Fatal("nil guard must be a no-op that allows")
	}
}

func TestThresholdLogic(t *testing.T) {
	g := &Guard{minFree: 100}
	g.freeBytes.Store(150)
	if !g.HasSpace(0) {
		t.Fatal("150 free with 100 floor: above floor should pass")
	}
	if !g.HasSpace(40) {
		t.Fatal("150-40=110 >= 100: should pass")
	}
	if g.HasSpace(60) {
		t.Fatal("150-60=90 < 100: should be refused")
	}
}

func TestConfigureDisabledNoPoller(t *testing.T) {
	g := &Guard{}
	g.configure("/nonexistent-root-xyz", 0) // disabled
	if g.stop != nil {
		t.Fatal("disabled configure must not start a poller")
	}
	if !g.HasSpace(1 << 30) {
		t.Fatal("disabled guard allows")
	}
}
