package socketio

import (
	"io"
	"log/slog"
	"testing"
	"time"
)

func TestNew_AResumedConnectionStillGoesThroughAuthentication(t *testing.T) {
	s := New(Options{Namespace: "/events", MaxDisconnectionDuration: 2 * time.Minute}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	recovery := s.IO().Opts().ConnectionStateRecovery()
	if recovery == nil {
		t.Fatal("connection recovery stays on")
	}
	if recovery.SkipMiddlewares() {
		t.Fatal("a resumed connection must run the auth middleware, or it arrives with no user and is dropped")
	}
}
