package middleware

import (
	"encoding/json"
	"net/http"

	"github.com/tidert/tidert/gateway/internal/globalcost"
)

// EnforceGlobalCost rejects requests when the running org-wide spend
// has reached the configured cap. Returns HTTP 402 with a structured
// detail block the client can branch on. The tracker is also called
// from the success path (in ChatHandler.recordResponseWithTrail) to
// increment the spend; this middleware is the gate only.
func EnforceGlobalCost(tracker *globalcost.Tracker) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if tracker == nil {
				next.ServeHTTP(w, r)
				return
			}
			ok, spent, cap := tracker.Allow()
			if !ok {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusPaymentRequired)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"detail": map[string]any{
						"code":      "global_cap_reached",
						"category":  "billing",
						"spent_usd": spent,
						"cap_usd":   cap,
						"message":   "Org-wide spending cap reached. Requests resume at the next period rollover.",
					},
				})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
