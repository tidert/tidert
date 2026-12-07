package server

import (
	"net/http"
	"sort"
	"strings"
)

func (d *Daemon) voiceStatus(w http.ResponseWriter, r *http.Request) {
	if uid := userIDOf(r.Context()); uid == "" || uid == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	var missing []string
	carriers := []string{}
	for id, mk := range voiceCarriers {
		if mk().Configured() {
			carriers = append(carriers, id)
		}
	}
	sort.Strings(carriers)
	if len(carriers) == 0 {
		missing = append(missing, "carrier")
	}
	country, stream := "", ""
	if d.cfg != nil {
		country = strings.ToUpper(strings.TrimSpace(d.cfg.Voice.DefaultCountry))
		stream = strings.TrimSpace(d.cfg.Voice.StreamURL)
	}
	if stream == "" {
		missing = append(missing, "stream_url")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ready":           len(missing) == 0,
		"carriers":        carriers,
		"default_country": country,
		"missing":         missing,
	})
}
