package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/tidert/tidert/gateway/internal/providercatalog"
)

func TestCatalog_EveryProviderAnswersThroughTheGateway(t *testing.T) {
	if os.Getenv("TIDE_CATALOG_LIVE") == "" {
		t.Skip("calls every provider of the catalogue on the internet; set TIDE_CATALOG_LIVE=1")
	}
	g := newGateway(t, nil)
	var failed []string
	for _, p := range providercatalog.All() {
		if p.Group == "local" {
			continue
		}
		base := p.BaseURL
		if len(p.Params()) > 0 {
			fake := map[string]string{}
			for _, k := range p.Params() {
				fake[k] = "0123456789abcdef0123456789abcdef"
			}
			base = p.Fill(fake)
			p.BaseURL = base
		}
		g.admin("POST", "/admin/providers", map[string]any{"slug": p.Slug, "name": p.Name, "base_url": p.BaseURL, "compat": p.Compat, "auth_type": "api_key", "env_var": p.EnvVar})
		cred := g.admin("POST", "/admin/credentials", map[string]any{"provider_slug": p.Slug, "label": "check", "raw_value": "sk-tidert-catalog-check"})
		alias := "check-" + p.Slug
		g.admin("POST", "/admin/models", map[string]any{"alias": alias, "provider_slug": p.Slug, "real_model_id": "tidert-catalog-check", "cost_per_1k_input_tokens": 0.001, "cost_per_1k_output_tokens": 0.001})
		g.admin("POST", "/admin/routes", map[string]any{"model_alias": alias, "credential_id": cred["id"], "priority": 1, "provider_slug": p.Slug, "real_model_id": "tidert-catalog-check", "compat": p.Compat, "base_url": p.BaseURL})
		res := g.admin("POST", "/admin/diag/quick-chat", map[string]any{"model": alias, "message": "hi", "max_tokens": 1})
		if e, _ := res["error"].(string); strings.Contains(e, "page not found") {
			if m := publicModel(p.BaseURL); m != "" {
				g.admin("PATCH", "/admin/models/"+alias, map[string]any{"real_model_id": m})
				routes := g.admin("GET", "/admin/routes", nil)
				for _, r := range routes["rows"].([]any) {
					if row := r.(map[string]any); row["model_alias"] == alias {
						g.admin("PATCH", "/admin/routes/"+row["id"].(string), map[string]any{"real_model_id": m})
					}
				}
				res = g.admin("POST", "/admin/diag/quick-chat", map[string]any{"model": alias, "message": "hi", "max_tokens": 1})
			}
		}
		status, _ := res["upstream_status"].(float64)
		msg, _ := res["error"].(string)
		low := strings.ToLower(msg)
		refused := status == 401 || status == 403 || (status == 400 && strings.Contains(low, "key"))
		answeredAboutTheModel := (status == 400 || status == 404 || status == 410 || status == 422) && strings.Contains(low, "model") && !strings.Contains(low, "page not found")
		line := fmt.Sprintf("%-14s %3.0f %s", p.Slug, status, firstLine(msg))
		t.Log(line)
		if !refused && !answeredAboutTheModel {
			failed = append(failed, line)
		}
	}
	if len(failed) > 0 {
		t.Fatalf("these providers did not answer as a real provider refusing a fake key:\n%s", strings.Join(failed, "\n"))
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 140 {
		s = s[:140]
	}
	return s
}

func publicModel(base string) string {
	resp, err := http.Get(base + "/models")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&list) != nil || len(list.Data) == 0 {
		return ""
	}
	return list.Data[len(list.Data)-1].ID
}
