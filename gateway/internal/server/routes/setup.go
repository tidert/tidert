package routes

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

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
	DatabaseFile      string
	RequestRestart    func()
	PingPostgres      func(ctx context.Context, url string) error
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
		"database":    map[string]any{"driver": h.DatabaseDriver, "editable": h.DatabaseFile != "" && h.RequestRestart != nil},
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

func pingPostgres(ctx context.Context, dsn string) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())
	return conn.Ping(ctx)
}

func writePrivate(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (h *SetupHandler) ChooseDatabase(w http.ResponseWriter, r *http.Request) {
	if !h.RequireAdmin(w, r) {
		return
	}
	if h.DatabaseFile == "" || h.RequestRestart == nil {
		refuse(w, http.StatusConflict, "database_fixed", errors.New("this gateway's database is set where it starts, in TIDE_GATEWAY_DATABASE_URL"))
		return
	}
	st, err := h.Accounts.SetupState(r.Context())
	if err != nil {
		setupFailed(w, r, err)
		return
	}
	if st.Finished {
		refuse(w, http.StatusConflict, "setup_finished", errors.New("the database is chosen during setup only"))
		return
	}
	var body struct {
		Driver string `json:"driver"`
		URL    string `json:"url"`
	}
	if !decodeStrict(w, r, &body) {
		return
	}
	content := ""
	switch body.Driver {
	case "sqlite":
	case "postgres":
		u, perr := url.Parse(strings.TrimSpace(body.URL))
		if perr != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" {
			refuse(w, http.StatusUnprocessableEntity, "invalid_url", errors.New("give a Postgres address such as postgres://user:password@host:5432/database"))
			return
		}
		ping := h.PingPostgres
		if ping == nil {
			ping = pingPostgres
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		err := ping(ctx, u.String())
		cancel()
		if err != nil {
			refuse(w, http.StatusUnprocessableEntity, "unreachable", errors.New("Postgres did not accept the connection: check the address, the user, the password and that the database exists"))
			return
		}
		content = u.String()
	default:
		refuse(w, http.StatusUnprocessableEntity, "invalid_driver", errors.New("the database is sqlite or postgres"))
		return
	}
	if body.Driver == h.DatabaseDriver && body.Driver == "sqlite" {
		writeJSON(w, http.StatusOK, map[string]any{"driver": "sqlite", "restart": false})
		return
	}
	if content == "" {
		if err := os.Remove(h.DatabaseFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			setupFailed(w, r, err)
			return
		}
	} else if err := writePrivate(h.DatabaseFile, content); err != nil {
		setupFailed(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"driver": body.Driver, "restart": true})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		h.RequestRestart()
	}()
}
