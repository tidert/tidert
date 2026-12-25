package server

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/tidert/tidert/runtime/internal/application/publicapi"
)

// The accounts of a channel: each user of the product connects their own number or bot, and the agent answers the people
// who write to it.

// v1PutChannelAccount connects an account of a user, who is created when they are new.
func (d *Daemon) v1PutChannelAccount(w http.ResponseWriter, r *http.Request) {
	p := v1ProjectOnly(w, r)
	if p == nil {
		return
	}
	var in struct {
		User     string         `json:"user"`
		Name     *string        `json:"name"`
		Email    *string        `json:"email"`
		Settings map[string]any `json:"settings"`
	}
	if !v1Decode(w, r, &in) || !v1LinkedUser(w, r, in.User) {
		return
	}
	if len(in.Settings) == 0 {
		v1Invalid(w, r, "settings", "required: what the channel needs to act for this account")
		return
	}
	st := publicapi.New(d.gdb)
	u, err := st.EnsureEndUser(r.Context(), p.Project.ID, in.User, publicapi.UserToken, "")
	if prob := v1UserErr(err); prob != nil {
		v1Fail(w, r, *prob)
		return
	}
	switch err := st.SetEndUserProfile(r.Context(), p.Project.ID, u.ID, in.Email, in.Name); {
	case errors.Is(err, publicapi.ErrBadInput):
		v1Fail(w, r, v1Problem{Status: http.StatusUnprocessableEntity, Code: "invalid_request", Message: "email must be a valid address; name at most 200 characters", Fields: map[string]string{"email": "valid address", "name": "at most 200 characters"}})
		return
	case err != nil:
		v1Fail(w, r, v1Problem{Status: http.StatusInternalServerError})
		return
	}
	d.v1ChannelOp(w, r, p, http.MethodPut, "accounts/"+url.PathEscape(chi.URLParam(r, "account")), nil, map[string]any{"user": in.User, "settings": in.Settings})
}

func (d *Daemon) v1ChannelAccount(w http.ResponseWriter, r *http.Request) {
	if p := v1ProjectOnly(w, r); p != nil {
		d.v1ChannelOp(w, r, p, r.Method, "accounts/"+url.PathEscape(chi.URLParam(r, "account")), nil, nil)
	}
}

func (d *Daemon) v1ChannelAccounts(w http.ResponseWriter, r *http.Request) {
	p := v1ProjectOnly(w, r)
	if p == nil {
		return
	}
	in := r.URL.Query()
	limit := 50
	if v := in.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			v1Invalid(w, r, "limit", "1 to 100")
			return
		}
		limit = n
	}
	d.v1ChannelOp(w, r, p, http.MethodGet, "accounts", url.Values{"user": {in.Get("user")}, "cursor": {in.Get("cursor")}, "limit": {strconv.Itoa(limit)}}, nil)
}
