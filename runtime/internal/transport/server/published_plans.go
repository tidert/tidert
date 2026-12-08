package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/application/publicapi"
)

// Plans of a published project: the creator's own offers for its end users,
// counted and enforced here (design: docs/design/end-user-plans.md).

func (d *Daemon) mountPublishedPlans(r chi.Router) {
	r.Get("/plans", d.listPublishedPlans)
	r.Put("/plans/{key}", d.savePublishedPlan)
	r.Delete("/plans/{key}", d.deletePublishedPlan)
	r.Get("/users/{user_id}/plan", d.getPublishedUserPlan)
	r.Put("/users/{user_id}/plan", d.setPublishedUserPlan)
}

func writePlanErr(w http.ResponseWriter, err error) {
	if errors.Is(err, publicapi.ErrPlanNotFound) {
		writeError(w, http.StatusNotFound, "plan_not_found", "no such plan in this project")
		return
	}
	writePublishedErr(w, err)
}

func (d *Daemon) listPublishedPlans(w http.ResponseWriter, r *http.Request) {
	owner, _, st, ok := d.publishedCaller(w, r)
	if !ok {
		return
	}
	plans, err := st.ListPlans(r.Context(), owner, chi.URLParam(r, "project_id"))
	if err != nil {
		writePlanErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plans": plans})
}

// PUT /plans/{key} — creates or replaces a plan.
func (d *Daemon) savePublishedPlan(w http.ResponseWriter, r *http.Request) {
	owner, _, st, ok := d.publishedCaller(w, r)
	if !ok {
		return
	}
	var p publicapi.Plan
	if err := readJSON(r, &p); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid plan")
		return
	}
	p.Key = chi.URLParam(r, "key")
	saved, err := st.SavePlan(r.Context(), owner, chi.URLParam(r, "project_id"), p)
	if err != nil {
		writePlanErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (d *Daemon) deletePublishedPlan(w http.ResponseWriter, r *http.Request) {
	owner, _, st, ok := d.publishedCaller(w, r)
	if !ok {
		return
	}
	if err := st.DeletePlan(r.Context(), owner, chi.URLParam(r, "project_id"), chi.URLParam(r, "key")); err != nil {
		if errors.Is(err, publicapi.ErrBadInput) {
			writeError(w, http.StatusConflict, "default_plan", "make another plan the default before deleting this one")
			return
		}
		writePlanErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d *Daemon) getPublishedUserPlan(w http.ResponseWriter, r *http.Request) {
	owner, _, st, ok := d.publishedCaller(w, r)
	if !ok {
		return
	}
	p, u, err := st.GetEndUser(r.Context(), owner, chi.URLParam(r, "project_id"), chi.URLParam(r, "user_id"))
	if err != nil {
		writePlanErr(w, err)
		return
	}
	view, err := st.UserPlan(r.Context(), p, u, time.Now())
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

type userPlanRequest struct {
	Plan   string             `json:"plan"`
	Until  *time.Time         `json:"until"`
	Limits *[]publicapi.Limit `json:"limits"`
}

// PUT /users/{user_id}/plan {plan, until?, limits?} — puts a person on a plan
// (” = the default), and sets or clears (limits: []) their own exceptions.
func (d *Daemon) setPublishedUserPlan(w http.ResponseWriter, r *http.Request) {
	owner, _, st, ok := d.publishedCaller(w, r)
	if !ok {
		return
	}
	var req userPlanRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid request")
		return
	}
	p, u, err := st.GetEndUser(r.Context(), owner, chi.URLParam(r, "project_id"), chi.URLParam(r, "user_id"))
	if err != nil {
		writePlanErr(w, err)
		return
	}
	if err := st.SetEndUserPlan(r.Context(), p.ID, u.ID, strings.TrimSpace(req.Plan), req.Until); err != nil {
		writePlanErr(w, err)
		return
	}
	if req.Limits != nil {
		ls := *req.Limits
		if len(ls) == 0 {
			ls = nil
		}
		if err := st.SetEndUserLimits(r.Context(), p.ID, u.ID, ls); err != nil {
			writePlanErr(w, err)
			return
		}
	}
	_, u, _ = st.GetEndUser(r.Context(), owner, p.ID, u.ID)
	view, err := st.UserPlan(r.Context(), p, u, time.Now())
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// messageQuota counts one message of an end user of a project against their
// plan and the project's ceilings. A nil block lets the message through. A
// failure to count never stops a conversation: it is logged.
func (d *Daemon) messageQuota(ctx context.Context, e *embedUser) *publicapi.Block {
	if d.gdb == nil || e == nil || e.Project == "" {
		return nil
	}
	id, ok := strings.CutPrefix(e.User, embedUserPrefix)
	if !ok {
		return nil
	}
	st := publicapi.New(d.gdb)
	p, err := st.ProjectByID(ctx, e.Project)
	if err != nil {
		return nil
	}
	u, err := st.EndUserByID(ctx, p.ID, id)
	if err != nil {
		return nil
	}
	b, err := st.Consume(ctx, p, u, publicapi.CounterMessages, 1, time.Now())
	if err != nil {
		slog.Warn("plans: a message could not be counted", "project", p.ID, "err", err)
		return nil
	}
	return b
}

// refuseVisitorMessage answers for a message an end user may not send: one
// past their quota.
func (d *Daemon) refuseVisitorMessage(w http.ResponseWriter, r *http.Request, e *embedUser) bool {
	if b := d.messageQuota(r.Context(), e); b != nil {
		writeQuotaReached(w, b)
		return true
	}
	return false
}

func writeQuotaReached(w http.ResponseWriter, b *publicapi.Block) {
	msg := "you reached your limit; it resets later"
	if b.Scope == "project" {
		msg = "this service reached its limit for now; try again later"
	}
	quota := map[string]any{"scope": b.Scope, "counter": b.Counter, "limit": b.Limit, "used": b.Used, "period": b.Period, "plan": b.Plan}
	if !b.ResetsAt.IsZero() {
		quota["resets_at"] = rfc3339(b.ResetsAt)
		if secs := int(time.Until(b.ResetsAt).Seconds()); secs > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(secs))
		}
	}
	writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "quota_reached", "message": msg, "quota": quota})
}

// GET /api/public/projects/me/plan (Authorization: Bearer eut_…) — the signed-in
// person's own plan, features and usage. Never anyone else's.
func (d *Daemon) publicMyPlan(w http.ResponseWriter, r *http.Request) {
	if d.gdb == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "database not ready")
		return
	}
	ident, err := d.exchangeEndUserToken(r.Context(), bearerOf(r))
	if err != nil || ident == nil || ident.Claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "a valid end-user token is required")
		return
	}
	project, _ := ident.Claims.Raw["project"].(string)
	id := strings.TrimPrefix(ident.Claims.UserID, embedUserPrefix)
	st := publicapi.New(d.gdb)
	p, err := st.ProjectByID(r.Context(), project)
	if err != nil {
		writeEndUserErr(w, err)
		return
	}
	u, err := st.EndUserByID(r.Context(), p.ID, id)
	if err != nil {
		writeEndUserErr(w, err)
		return
	}
	view, err := st.UserPlan(r.Context(), p, u, time.Now())
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// appUserPlan is ctx.plans for the code of appID: read ("get") or change
// ("set") the plan of one of the app's accounts.
func (d *Daemon) appUserPlan(ctx context.Context, appID, userID, op, plan string, until *time.Time) (publicapi.PlanView, error) {
	p, u, err := d.appUserOf(ctx, appID, userID)
	if err != nil {
		return publicapi.PlanView{}, err
	}
	st := publicapi.New(d.gdb)
	switch op {
	case "set":
		if err := st.SetEndUserPlan(ctx, p.ID, u.ID, strings.TrimSpace(plan), until); err != nil {
			if errors.Is(err, publicapi.ErrPlanNotFound) {
				return publicapi.PlanView{}, errors.New("no plan '" + plan + "' in this app")
			}
			slog.Error("plans: set failed", "app", appID, "err", err)
			return publicapi.PlanView{}, errors.New("the plan could not be changed; try again")
		}
		_, u, _ = st.GetEndUser(ctx, p.OwnerScope, p.ID, u.ID)
	case "get":
	default:
		return publicapi.PlanView{}, errors.New("op must be get or set")
	}
	return st.UserPlan(ctx, p, u, time.Now())
}
