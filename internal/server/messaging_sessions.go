package server

import "sync"

var messagingSessions sync.Map

func markMessagingSession(sid string) {
	if sid != "" {
		messagingSessions.Store(sid, struct{}{})
	}
}

func isMessagingSession(sid string) bool {
	if sid == "" {
		return false
	}
	_, ok := messagingSessions.Load(sid)
	return ok
}
