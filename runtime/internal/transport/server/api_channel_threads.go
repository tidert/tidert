package server

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

const threadMetaMax = 100

type threadParticipant struct {
	Kind   string `json:"kind"`
	Handle string `json:"handle,omitempty"`
}

type threadMeta struct {
	Participants []threadParticipant `json:"participants"`
	Messages     int                 `json:"messages"`
	LastAuthor   *threadParticipant  `json:"last_author,omitempty"`
}

func (d *Daemon) getChannelThreadsMeta(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	userID := userIDOf(r.Context())
	if !d.isChannelApp(r.Context(), appID) {
		writeError(w, http.StatusNotFound, "not_a_channel", "not a channel")
		return
	}
	out := map[string]threadMeta{}
	for _, sid := range strings.Split(r.URL.Query().Get("sessions"), ",") {
		sid = strings.TrimSpace(sid)
		if sid == "" || len(out) >= threadMetaMax {
			continue
		}
		if _, done := out[sid]; done {
			continue
		}
		owner, app, err := d.sessionOwnerApp(sid)
		if err != nil || owner != userID || app != appID {
			continue
		}
		out[sid] = d.threadMetaOf(sid)
	}
	writeJSON(w, http.StatusOK, map[string]any{"threads": out})
}

func (d *Daemon) threadMetaOf(sid string) threadMeta {
	meta := threadMeta{Participants: []threadParticipant{}}
	res, err := sessionstore.ReadJSONL(d.sessionPaths.EventsFile(sid), sessionstore.JSONLBestEffort, "")
	if err != nil {
		return meta
	}
	seen := map[string]bool{}
	for _, ev := range res.Events {
		if ev.Message == nil || (ev.Type != sessionstore.EventUserMessage && ev.Type != sessionstore.EventAssistantMessage) {
			continue
		}
		if strings.TrimSpace(ev.Message.Content) == "" {
			continue
		}
		p := threadParticipant{Kind: "human"}
		if handle, _ := agentAuthorOf(ev.Message.Extra); handle != "" {
			p = threadParticipant{Kind: "agent", Handle: handle}
		} else if ev.Type == sessionstore.EventAssistantMessage {
			continue
		}
		meta.Messages++
		last := p
		meta.LastAuthor = &last
		key := p.Kind + ":" + p.Handle
		if !seen[key] {
			seen[key] = true
			meta.Participants = append(meta.Participants, p)
		}
	}
	return meta
}
