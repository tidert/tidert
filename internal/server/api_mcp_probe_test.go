package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestMCPProbe_Validation(t *testing.T) {
	d := &Daemon{}
	r := chi.NewRouter()
	r.Post("/api/mcp/probe", d.mcpProbe)

	t.Run("stdio_requires_command", func(t *testing.T) {
		body, _ := json.Marshal(map[string]any{"transport": "stdio"})
		req := httptest.NewRequest(http.MethodPost, "/api/mcp/probe", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("http_requires_url", func(t *testing.T) {
		body, _ := json.Marshal(map[string]any{"transport": "streamable_http"})
		req := httptest.NewRequest(http.MethodPost, "/api/mcp/probe", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("bad_stdio_command_returns_probe_error", func(t *testing.T) {
		body, _ := json.Marshal(map[string]any{
			"transport": "stdio",
			"command":   "__fluxrt_mcp_probe_missing_binary__",
			"timeout":   2,
		})
		req := httptest.NewRequest(http.MethodPost, "/api/mcp/probe", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502; body=%s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out["ok"] != false {
			t.Fatalf("ok = %v, want false", out["ok"])
		}
		if out["error"] == nil || out["error"] == "" {
			t.Fatalf("expected error string, got %#v", out)
		}
	})
}
