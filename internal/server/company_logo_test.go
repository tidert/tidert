package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func logoHarness(t *testing.T) *appMgrHarness {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	h := newIdentitiesHarness(t)
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Get("/api/company-profile", h.daemon.getCompanyProfile)
		r.Post("/api/company-profile/files/{field}", h.daemon.uploadCompanyFile)
		r.Get("/api/company-profile/files/{field}", h.daemon.getCompanyFile)
	})
	return h
}

func postLogo(t *testing.T, h *appMgrHarness, user string, data []byte) *httptest.ResponseRecorder {
	return postCompanyFile(t, h, user, "logo", data)
}

func postCompanyFile(t *testing.T, h *appMgrHarness, user, field string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "logo.png")
	_, _ = fw.Write(data)
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/company-profile/files/"+field, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-User-ID", user)
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	return rec
}

func tinyPNG(t *testing.T) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 4, 2))
	img.Set(0, 0, color.RGBA{139, 69, 19, 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCompanyLogo_APNGIsStoredWhereAgentsCanReadItAndLandsInTheProfile(t *testing.T) {
	h := logoHarness(t)
	rec := postLogo(t, h, "alice", tinyPNG(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Logo string `json:"path"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if !strings.Contains(out.Logo, "/.fluxrt/workdirs/_company/alice/logo.png") {
		t.Fatalf("stored in the company folder agents can read: %q", out.Logo)
	}
	if b, err := os.ReadFile(out.Logo); err != nil || len(b) == 0 {
		t.Fatalf("the file is on disk: %v", err)
	}
	code, prof := h.do(t, "GET", "/api/company-profile", "alice", nil)
	answers, _ := prof["answers"].(map[string]any)
	logo, _ := answers["logo"].(map[string]any)
	if code != http.StatusOK || logo["value"] != out.Logo {
		t.Fatalf("the profile points at the logo for every agent: %d %v", code, prof)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/company-profile/files/logo", nil)
	req.Header.Set("X-User-ID", "alice")
	get := httptest.NewRecorder()
	h.mux.ServeHTTP(get, req)
	if get.Code != http.StatusOK || get.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("the logo can be shown back: %d %s", get.Code, get.Header().Get("Content-Type"))
	}
}

func TestCompanyLogo_AFileThatIsNotAnImageIsRefused(t *testing.T) {
	h := logoHarness(t)
	if rec := postLogo(t, h, "alice", []byte("#!/bin/sh\necho not an image\n")); rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("a renamed script is refused: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postLogo(t, h, "alice", bytes.Repeat([]byte{0x89}, 6<<20)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("an oversized file is refused: %d", rec.Code)
	}
}

func TestCompanyFile_ALetterheadPDFReplacesAnImageAndBadFieldNamesAreRefused(t *testing.T) {
	h := logoHarness(t)
	if rec := postCompanyFile(t, h, "alice", "letterhead", tinyPNG(t)); rec.Code != http.StatusOK {
		t.Fatalf("first upload: %d", rec.Code)
	}
	pdf := []byte("%PDF-1.4\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF\n")
	rec := postCompanyFile(t, h, "alice", "letterhead", pdf)
	if rec.Code != http.StatusOK {
		t.Fatalf("a PDF letterhead is accepted: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if !strings.HasSuffix(out.Path, "/letterhead.pdf") {
		t.Fatalf("stored as a PDF: %q", out.Path)
	}
	if _, err := os.Stat(strings.TrimSuffix(out.Path, ".pdf") + ".png"); !os.IsNotExist(err) {
		t.Fatalf("the replaced image is gone, so agents never pick the stale one: %v", err)
	}
	for _, bad := range []string{"..", "Logo", "a-b", "x%2F..%2Fy"} {
		if rec := postCompanyFile(t, h, "alice", bad, pdf); rec.Code == http.StatusOK {
			t.Fatalf("field %q must be refused", bad)
		}
	}
}
