package routes

import (
	"encoding/json"
	"net/http"

	"github.com/tidert/tidert/gateway/internal/db"
)

type HealthHandler struct {
	DB *db.Pool
}

func Healthz(w http.ResponseWriter, r *http.Request) {
	HealthzOf("")(w, r)
}

func HealthzOf(instance string) http.HandlerFunc {
	body := map[string]string{"status": "ok"}
	if instance != "" {
		body["instance"] = instance
	}
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}
}

func (h *HealthHandler) Readyz(w http.ResponseWriter, r *http.Request) {
	dbOK := false
	healthyCreds := int64(0)
	issues := []string{}
	if h.DB != nil {
		if perr := h.DB.Ping(r.Context()); perr == nil {
			dbOK = true
			_ = h.DB.QueryRow(r.Context(), `SELECT COUNT(*) FROM gateway_credentials WHERE status='active'`).Scan(&healthyCreds)
		} else {
			issues = append(issues, "db_ping_failed: "+perr.Error())
		}
	} else {
		issues = append(issues, "no_db_configured")
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":              "ready",
		"db":                  dbOK,
		"healthy_credentials": healthyCreds,
		"issues":              issues,
	})
}

func ReadyzPlain(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":              "ready",
		"db":                  false,
		"healthy_credentials": 0,
		"issues":              []string{"no_db_configured"},
	})
}
