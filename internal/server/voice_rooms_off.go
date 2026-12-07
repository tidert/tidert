//go:build !livekit

package server

import "net/http"

// POST /api/apps/{app_id}/sessions/{session_id}/voice/room
func (d *Daemon) openVoiceRoom(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusServiceUnavailable, "voice_rooms_unavailable", "this server was built without voice rooms")
}
