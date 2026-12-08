package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/fluxrt/fluxrt/runtime/internal/application/clientpage"
)

// Page control: the daemon asking a visitor's own browser to look at, or act
// on, the page they have open.
//
// Two halves, both thin. Outbound goes over the socket the session already
// holds — the same one that carries messages, so nothing new is opened and a
// page that lost its connection cannot be reached, which is the right answer.
// Inbound is an ordinary POST, because a browser replying to a request is a
// request of its own and does not deserve a second protocol.

// errNoRealtime is what a tool gets when the daemon has no socket at all —
// a headless run, or a client that never connected. Named rather than silent:
// "the page could not be reached" is the right thing for an agent to read.
var errNoRealtime = errors.New("no realtime connection to this page")

// socketTransport sends a request to the page attached to one session.
type socketTransport struct{ d *Daemon }

func (t socketTransport) Send(ctx context.Context, sessionID string, req clientpage.Request) error {
	if t.d.rt == nil {
		return errNoRealtime
	}
	return t.d.rt.Emit(ctx, bridgeNamespace, "session:"+sessionID, "page_request", req)
}

// attachClientPage binds a visitor's page to a session, so a tool can find it.
//
// Called when an embedded chat announces that it has a host page it is allowed
// to drive. Sessions without one are the ordinary case and simply never get a
// driver.
func (d *Daemon) attachClientPage(sessionID string) {
	if sessionID == "" {
		return
	}
	clientpage.Attach(sessionID,
		clientpage.NewDriver(socketTransport{d}, sessionID, clientpage.DefaultTimeout))
}

type pageResponseRequest struct {
	clientpage.Response
}

// postPageResponse takes an answer back from a visitor's browser.
//
// Scoped to a session the caller owns, like every other session route: an
// answer is only ever routed to the call that session is waiting on, so one
// visitor cannot resolve another's.
func (d *Daemon) postPageResponse(w http.ResponseWriter, r *http.Request) {
	sid := sessionIDParam(r)
	if _, err := d.requireOwnedSession(r.Context(), sid); err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	var req pageResponseRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if req.ID == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "id is required")
		return
	}
	// False means nobody was waiting: the call already timed out, or this
	// session has no page attached. Worth reporting rather than swallowing —
	// it is the signal that the far side is too slow, or that something is
	// answering questions nobody asked.
	delivered := clientpage.Deliver(sid, req.Response)
	writeJSON(w, http.StatusOK, map[string]any{"delivered": delivered})
}

// postPageAttach is how an embedded chat says it has a page it may drive.
func (d *Daemon) postPageAttach(w http.ResponseWriter, r *http.Request) {
	sid := sessionIDParam(r)
	if _, err := d.requireOwnedSession(r.Context(), sid); err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	d.attachClientPage(sid)
	writeJSON(w, http.StatusOK, map[string]any{"attached": true})
}

// postPageDetach releases the page, and anything waiting on it.
func (d *Daemon) postPageDetach(w http.ResponseWriter, r *http.Request) {
	sid := sessionIDParam(r)
	if _, err := d.requireOwnedSession(r.Context(), sid); err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	clientpage.Detach(sid)
	writeJSON(w, http.StatusOK, map[string]any{"attached": false})
}
