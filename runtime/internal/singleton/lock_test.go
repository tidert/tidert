package singleton

import (
	"errors"
	"testing"
)

// Two daemons on one data directory share a database, an apps tree and a
// session store: the newcomer corrupts the state of the one already serving.
// Running them on different ports does not make that safe, so the guarantee
// cannot be a port check.

func TestSecondAcquireIsRefused(t *testing.T) {
	dir := t.TempDir()

	first, err := Acquire(dir)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	defer first.Release()

	second, err := Acquire(dir)
	if err == nil {
		second.Release()
		t.Fatal("a second daemon acquired the same lock")
	}
	var running *ErrAlreadyRunning
	if !errors.As(err, &running) {
		t.Fatalf("error = %v, want ErrAlreadyRunning", err)
	}
}

func TestReleasingLetsTheNextOneIn(t *testing.T) {
	dir := t.TempDir()

	first, err := Acquire(dir)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	first.Release()

	second, err := Acquire(dir)
	if err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
	second.Release()
}

func TestASeparateDataDirectoryIsNotBlocked(t *testing.T) {
	// A developer daemon on its own directory shares nothing, so forbidding it
	// would be gratuitous - the lock protects state, not the machine.
	a, err := Acquire(t.TempDir())
	if err != nil {
		t.Fatalf("acquire A: %v", err)
	}
	defer a.Release()

	b, err := Acquire(t.TempDir())
	if err != nil {
		t.Fatalf("acquire B: %v", err)
	}
	b.Release()
}

func TestReleaseIsSafeTwice(t *testing.T) {
	l, err := Acquire(t.TempDir())
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	l.Release()
	l.Release()
}
