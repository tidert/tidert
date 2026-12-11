package server

import (
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

// busEventWaiter adapts the session bus to meta.EventWaiter: it lets the wait
// tool subscribe to a session's events and returns a cancel func. Thin on
// purpose - the bus already owns delivery, back-pressure and cleanup.
type busEventWaiter struct {
	store *sessionstore.Bus
}

func (w busEventWaiter) Subscribe(sessionID string, cb func(sessionstore.Event)) (func(), error) {
	sub, err := w.store.Subscribe(sessionID, cb)
	if err != nil {
		return func() {}, err
	}
	return sub.Cancel, nil
}
