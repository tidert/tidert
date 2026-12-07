package module

import (
	"context"
	"testing"
)

func TestStopAModuleThatNeverStartedIsNoError(t *testing.T) {
	var b Base
	b.state.s = StateLoaded
	if err := b.Stop(context.Background()); err != nil {
		t.Fatalf("stopping a module that never started: %v", err)
	}
	if err := b.Stop(context.Background()); err != nil {
		t.Fatalf("stopping it twice: %v", err)
	}
}
