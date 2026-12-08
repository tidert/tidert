package server

import (
	"context"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

const channelThreadTitlePrefix = "[thread:"

func (d *Daemon) channelMainSession(appID, userID string) string {
	if d.sessionPaths.Root == "" || appID == "" || userID == "" {
		return ""
	}
	best, bestAt := "", int64(0)
	_ = filepath.WalkDir(d.sessionPaths.Root, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() || e.Name() != "meta.json" {
			return nil
		}
		meta, merr := sessionstore.ReadMeta(path)
		if merr != nil || meta == nil || meta.AppID != appID || meta.UserID != userID || meta.SessionID == "" {
			return nil
		}
		if _, _, isSub := sessionstore.SubAgentSession(meta.SessionID); isSub || strings.HasPrefix(meta.Title, channelThreadTitlePrefix) {
			return nil
		}
		at := meta.UpdatedAtNano
		if at == 0 {
			at = meta.StartedAtNano
		}
		if best == "" || at > bestAt {
			best, bestAt = meta.SessionID, at
		}
		return nil
	})
	return best
}

func (d *Daemon) channelMainForPrincipal(ctx context.Context, principal, channelApp string) string {
	if !d.isChannelApp(ctx, channelApp) {
		return ""
	}
	return d.channelMainSession(channelApp, principal)
}

// GET /api/apps/{app_id}/channel/main
func (d *Daemon) getChannelMain(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	userID := userIDOf(r.Context())
	if !d.isChannelApp(r.Context(), appID) {
		writeError(w, http.StatusNotFound, "not_a_channel", "not a channel")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session_id": d.channelMainSession(appID, userID)})
}

func (d *Daemon) reuseChannelMain(w http.ResponseWriter, r *http.Request, req createSessionRequest, main, appID, userID string) {
	resp := map[string]any{
		"session_id": main, "app_id": appID, "user_id": userID, "channel": true, "reused": true,
		"started_at": time.Now().UTC().Format(time.RFC3339Nano), "instance_id": d.envelopeBuilder.InstanceID,
	}
	if st, err := d.sessionStore.State(main); err == nil && st != nil {
		st.RLock()
		resp["workdir"], resp["title"] = st.Workdir, st.Title
		st.RUnlock()
	}
	if req.Message != "" {
		seq, err := d.channelPostMsg(r.Context(), main, req.Message, d.resolveGatewayJWT(r), req.ClientMessageID, req.Skill, d.resolveQuotes(r.Context(), userID, req.Quotes)...)
		if err != nil {
			writeError(w, http.StatusBadRequest, "channel_post_failed", err.Error())
			return
		}
		resp["first_message"] = map[string]any{"seq": seq}
	}
	writeJSON(w, http.StatusOK, resp)
}
