package server

import (
	"context"
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

const waProblemDisconnected = "disconnected"

func (d *Daemon) disconnectMetaPage(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	var page models.MetaPage
	if d.gdb.WithContext(r.Context()).First(&page, "id = ? AND user_id = ?", chi.URLParam(r, "id"), userID).Error != nil {
		writeError(w, http.StatusNotFound, "not_found", "no such connection")
		return
	}
	if err := d.releaseMetaPage(r.Context(), page); err != nil {
		writeError(w, http.StatusBadGateway, "unlink_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"disconnected": true})
}

// releaseMetaPage unsubscribes a page from the app and turns it off.
func (d *Daemon) releaseMetaPage(ctx context.Context, page models.MetaPage) error {
	if page.Via == viaMeta {
		token, _ := d.metaSecrets(&page)
		if token != "" {
			_ = waGraph(ctx, http.MethodDelete, "/"+url.PathEscape(page.PageID)+"/subscribed_apps", token, nil, nil)
		}
	}
	return d.gdb.WithContext(ctx).Model(&models.MetaPage{}).Where("id = ?", page.ID).Update("enabled", false).Error
}

func (d *Daemon) disconnectWhatsAppLine(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	var line models.WhatsAppLine
	if d.gdb.WithContext(r.Context()).First(&line, "id = ? AND user_id = ?", chi.URLParam(r, "line_id"), userID).Error != nil {
		writeError(w, http.StatusNotFound, "not_found", "no such WhatsApp line")
		return
	}
	if err := d.releaseWhatsAppLine(r.Context(), line); err != nil {
		writeError(w, http.StatusBadGateway, "unlink_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"disconnected": true})
}

// releaseWhatsAppLine turns a line off.
func (d *Daemon) releaseWhatsAppLine(ctx context.Context, line models.WhatsAppLine) error {
	return d.gdb.WithContext(ctx).Model(&models.WhatsAppLine{}).Where("id = ?", line.ID).Updates(map[string]any{"enabled": false, "problem": waProblemDisconnected}).Error
}
