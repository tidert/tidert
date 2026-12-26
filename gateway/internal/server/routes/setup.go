package routes

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/tidert/tidert/gateway/internal/accounts"
	"github.com/tidert/tidert/gateway/internal/auth"
	"github.com/tidert/tidert/gateway/internal/server/middleware"
)

type SetupHandler struct {
	Accounts          *accounts.Store
	RequireAdmin      func(http.ResponseWriter, *http.Request) bool
	DatabaseDriver    string
	TrustProxyHeaders bool
}

func setupFailed(w http.ResponseWriter, r *http.Request, err error) {
	log.Error().Err(err).Str("path", r.URL.Path).Msg("request failed")
	writeJSON(w, http.StatusInternalServerError, map[string]any{"detail": "internal_error"})
}

func refuse(w http.ResponseWriter, status int, code string, err error) {
	writeJSON(w, status, map[string]any{"detail": map[string]any{"code": code, "message": err.Error()}})
}

func (h *SetupHandler) Status(w http.ResponseWriter, r *http.Request) {
	st, err := h.Accounts.SetupState(r.Context())
	if err != nil {
		setupFailed(w, r, err)
		return
	}
	has, err := h.Accounts.HasAccount(r.Context())
	if err != nil {
		setupFailed(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"finished": st.Finished, "password_sign_in": has})
}

func (h *SetupHandler) State(w http.ResponseWriter, r *http.Request) {
	if !h.RequireAdmin(w, r) {
		return
	}
	st, err := h.Accounts.SetupState(r.Context())
	if err != nil {
		setupFailed(w, r, err)
		return
	}
	has, err := h.Accounts.HasAccount(r.Context())
	if err != nil {
		setupFailed(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"finished":    st.Finished,
		"skipped":     st.Skipped,
		"has_account": has,
		"database":    map[string]any{"driver": h.DatabaseDriver},
	})
}

type credentialsBody struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (h *SetupHandler) CreateAccount(w http.ResponseWriter, r *http.Request) {
	if !h.RequireAdmin(w, r) {
		return
	}
	var body credentialsBody
	if !decodeStrict(w, r, &body) {
		return
	}
	_, err := h.Accounts.CreateFirst(r.Context(), body.Username, body.Password)
	switch {
	case errors.Is(err, accounts.ErrAccountExists):
		refuse(w, http.StatusConflict, "account_exists", err)
	case errors.Is(err, accounts.ErrInvalidUsername):
		refuse(w, http.StatusUnprocessableEntity, "invalid_username", err)
	case errors.Is(err, accounts.ErrWeakPassword), errors.Is(err, accounts.ErrLongPassword):
		refuse(w, http.StatusUnprocessableEntity, "weak_password", err)
	case err != nil:
		setupFailed(w, r, err)
	default:
		writeJSON(w, http.StatusCreated, map[string]any{"username": accounts.NormalizeUsername(body.Username)})
	}
}

func (h *SetupHandler) Finish(w http.ResponseWriter, r *http.Request) {
	if !h.RequireAdmin(w, r) {
		return
	}
	var body struct {
		Skipped bool `json:"skipped"`
	}
	if !decodeStrict(w, r, &body) {
		return
	}
	by := ""
	if p, ok := auth.FromContext(r.Context()); ok && p != nil {
		by = p.UserID
	}
	if err := h.Accounts.FinishSetup(r.Context(), body.Skipped, by); err != nil {
		setupFailed(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"finished": true, "skipped": body.Skipped})
}

func (h *SetupHandler) Reopen(w http.ResponseWriter, r *http.Request) {
	if !h.RequireAdmin(w, r) {
		return
	}
	if err := h.Accounts.ReopenSetup(r.Context()); err != nil {
		setupFailed(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"finished": false})
}

func (h *SetupHandler) Login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var body credentialsBody
	if !decodeStrict(w, r, &body) {
		return
	}
	token, exp, err := h.Accounts.Login(r.Context(), body.Username, body.Password, middleware.ClientIP(r, h.TrustProxyHeaders))
	switch {
	case errors.Is(err, accounts.ErrTooManyAttempts):
		w.Header().Set("Retry-After", "900")
		refuse(w, http.StatusTooManyRequests, "too_many_attempts", err)
	case errors.Is(err, accounts.ErrBadCredentials):
		refuse(w, http.StatusUnauthorized, "bad_credentials", err)
	case err != nil:
		setupFailed(w, r, err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{
			"token":      token,
			"expires_at": exp.UTC().Format(time.RFC3339),
			"expires_in": int(time.Until(exp).Seconds()),
		})
	}
}

func (h *SetupHandler) Logout(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if strings.HasPrefix(token, auth.AccountSessionPrefix) {
		if err := h.Accounts.Logout(r.Context(), token); err != nil {
			setupFailed(w, r, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
