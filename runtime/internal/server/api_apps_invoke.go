package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/runtime"
)

type invokeOneShotRequest struct {
	Input          string  `json:"input"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
}

func (d *Daemon) invokeOneShotApp(w http.ResponseWriter, r *http.Request) {
	if d.oneShot == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "one_shot invocation is not ready")
		return
	}
	appID := chi.URLParam(r, "app_id")
	userID := userIDOf(r.Context())

	app, err := d.appMgr.GetApp(r.Context(), appID)
	if err != nil || !d.appRunnable(r.Context(), app, userID) {
		writeError(w, http.StatusNotFound, "app_not_found", "app \""+appID+"\" is not installed or not enabled")
		return
	}

	var req invokeOneShotRequest
	if r.ContentLength > 0 {
		if err := readJSONLenient(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
	}
	timeout := time.Duration(req.TimeoutSeconds * float64(time.Second))
	effectiveTimeout := timeout
	if effectiveTimeout <= 0 {
		effectiveTimeout = runtime.DefaultOneShotTimeout
	}
	if rc := http.NewResponseController(w); rc != nil {
		_ = rc.SetWriteDeadline(time.Now().Add(effectiveTimeout + 10*time.Second))
	}

	start := time.Now()
	res, err := d.oneShot.InvokeOneShot(r.Context(), runtime.OneShotInvokeRequest{
		TargetAppID: appID,
		UserID:      userID,
		UserJWT:     d.resolveGatewayJWT(r),
		Input:       req.Input,
		Timeout:     timeout,
	})
	if err != nil {
		switch {
		case errors.Is(err, runtime.ErrOneShotAppNotFound):
			writeError(w, http.StatusNotFound, "app_not_found", err.Error())
		case errors.Is(err, runtime.ErrOneShotNotOneShotMode):
			writeError(w, http.StatusUnprocessableEntity, "not_one_shot", err.Error())
		case errors.Is(err, runtime.ErrOneShotInputRequired):
			writeError(w, http.StatusBadRequest, "input_required", err.Error())
		case errors.Is(err, runtime.ErrOneShotDepthExceeded):
			writeError(w, http.StatusUnprocessableEntity, "call_depth_exceeded", err.Error())
		case errors.Is(err, context.DeadlineExceeded):
			writeError(w, http.StatusGatewayTimeout, "invoke_timeout", err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "invoke_failed", err.Error())
		}
		return
	}

	var output any = res.Content
	if res.JSON != nil {
		output = res.JSON
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"output":      output,
		"app_id":      appID,
		"duration_ms": time.Since(start).Milliseconds(),
	})
}
