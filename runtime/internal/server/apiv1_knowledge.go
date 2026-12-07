package server

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"
)

const v1ScopeKnowledgeRead = "knowledge:read"

func (d *Daemon) mountAPIv1Knowledge(r chi.Router) {
	r.Get("/knowledge", d.v1ListKnowledge)
	r.Post("/knowledge/{kb}/search", d.v1SearchKnowledge)
}

func (d *Daemon) v1ListKnowledge(w http.ResponseWriter, r *http.Request) {
	if !d.v1Allow(w, r, v1ScopeKnowledgeRead) {
		return
	}
	x := d.v1Call(r, http.MethodGet, "/api/kb", nil, nil)
	if x.Status != http.StatusOK {
		v1Relay(w, r, x)
		return
	}
	var body struct {
		Bases []map[string]any `json:"knowledge_bases"`
	}
	if x.decode(&body) != nil {
		v1Fail(w, r, v1Problem{Status: http.StatusBadGateway, Code: "upstream", Message: "knowledge could not be read"})
		return
	}
	out := make([]map[string]any, 0, len(body.Bases))
	for _, b := range body.Bases {
		out = append(out, map[string]any{"id": b["id"], "name": b["name"], "created_at": b["created_at"]})
	}
	v1OK(w, http.StatusOK, map[string]any{"knowledge": out})
}

func (d *Daemon) v1SearchKnowledge(w http.ResponseWriter, r *http.Request) {
	if !d.v1Allow(w, r, v1ScopeKnowledgeRead) {
		return
	}
	var in struct {
		Query string `json:"query"`
		TopK  int    `json:"top_k"`
	}
	if !v1Decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Query) == "" || len(in.Query) > 2000 {
		v1Invalid(w, r, "query", "1 to 2000 characters")
		return
	}
	if in.TopK <= 0 || in.TopK > 20 {
		in.TopK = 8
	}
	kb := chi.URLParam(r, "kb")
	x := d.v1Call(r, http.MethodPost, "/api/kb/"+url.PathEscape(kb)+"/query", nil, map[string]any{"query": in.Query, "top_k": in.TopK})
	if x.Status != http.StatusOK {
		v1Relay(w, r, x)
		return
	}
	var out map[string]any
	if x.decode(&out) != nil {
		v1Fail(w, r, v1Problem{Status: http.StatusBadGateway, Code: "upstream", Message: "the search could not be read"})
		return
	}
	v1OK(w, http.StatusOK, out)
}
