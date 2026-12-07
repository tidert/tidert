package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/background/adapter/cron"
)

const schedulePreviewRuns = 5

type schedulePreviewRequest struct {
	Schedule string `json:"schedule"`
	Timezone string `json:"timezone"`
	Count    int    `json:"count"`
}

func (d *Daemon) previewSchedule(w http.ResponseWriter, r *http.Request) {
	var req schedulePreviewRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	expr := strings.TrimSpace(req.Schedule)
	if expr == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "schedule is required")
		return
	}
	zone := strings.TrimSpace(req.Timezone)
	if zone == "" {
		zone = time.Local.String()
	}

	sched, err := cron.ParseIn(expr, req.Timezone)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       false,
			"schedule": expr,
			"error":    err.Error(),
			"timezone": zone,
		})
		return
	}
	zone = sched.Zone()

	count := req.Count
	if count <= 0 || count > schedulePreviewRuns {
		count = schedulePreviewRuns
	}
	runs := make([]string, 0, count)
	at := time.Now()
	for i := 0; i < count; i++ {
		next := sched.Next(at)
		if next.IsZero() {
			break
		}
		runs = append(runs, next.Format(time.RFC3339))
		at = next
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"schedule":   expr,
		"next":       runs,
		"timezone":   zone,
		"local_zone": time.Local.String(),
	})
}
