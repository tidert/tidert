package routes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tidert/tidert/gateway/internal/db"
)

func stackHandler(t *testing.T) *AdminStackHandler {
	t.Helper()
	ctx := context.Background()
	pool, err := db.New(ctx, "sqlite:"+filepath.Join(t.TempDir(), "stack.db"))
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := db.ApplyEmbeddedMigrations(ctx, pool); err != nil {
		t.Fatalf("migrations: %v", err)
	}
	return &AdminStackHandler{AdminHandler: &AdminHandler{DB: pool}}
}

func stackCall(h *AdminStackHandler, method, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/admin/stack/applied", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	if method == http.MethodGet {
		h.GetApplied(w, r)
	} else {
		h.PutApplied(w, r)
	}
	return w
}

func TestStackApplied_RecordsReplacesAndForgets(t *testing.T) {
	h := stackHandler(t)
	if w := stackCall(h, http.MethodGet, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"objects":{}`) {
		t.Fatalf("empty trace: %d %s", w.Code, w.Body)
	}
	w := stackCall(h, http.MethodPut, `{"revision":"68b82e2","objects":{"plans/pro":{"source":"0123456789abcdef","live":"fedcba9876543210"},"models/openai/gpt-5":{"source":"aaaaaaaa","live":"bbbbbbbb"}}}`)
	if w.Code != 200 {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	w = stackCall(h, http.MethodPut, `{"revision":"9f00aa1","objects":{"plans/pro":{"source":"1111111111111111","live":"2222222222222222"}},"forget":["models/openai/gpt-5"]}`)
	if w.Code != 200 {
		t.Fatalf("second put: %d %s", w.Code, w.Body)
	}
	w = stackCall(h, http.MethodGet, "")
	var got struct {
		Objects map[string]map[string]string `json:"objects"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Objects) != 1 {
		t.Fatalf("want only plans/pro, got %v", got.Objects)
	}
	pro := got.Objects["plans/pro"]
	if pro["source"] != "1111111111111111" || pro["live"] != "2222222222222222" || pro["revision"] != "9f00aa1" || pro["applied_at"] == "" {
		t.Fatalf("plans/pro not replaced: %v", pro)
	}
}

func TestStackApplied_RefusesWhatIsNotATrace(t *testing.T) {
	h := stackHandler(t)
	for _, body := range []string{
		`{"objects":{"no-slash":{"source":"aaaaaaaa","live":"bbbbbbbb"}}}`,
		`{"objects":{"plans/pro":{"source":"not-hex!","live":"bbbbbbbb"}}}`,
		`{"objects":{"plans/pro":{"source":"AAAAAAAA","live":"bbbbbbbb"}}}`,
		`{"objects":{"plans/pro":{"source":"aaaaaaaa","live":""}}}`,
		`{"objects":{"plans/a\u0000b":{"source":"aaaaaaaa","live":"bbbbbbbb"}}}`,
		`{"forget":["nope"]}`,
		`{"revision":"` + strings.Repeat("r", 201) + `"}`,
	} {
		if w := stackCall(h, http.MethodPut, body); w.Code != 400 {
			t.Fatalf("%s: want 400, got %d %s", body, w.Code, w.Body)
		}
	}
	if w := stackCall(h, http.MethodGet, ""); !strings.Contains(w.Body.String(), `"objects":{}`) {
		t.Fatalf("a refused call must write nothing: %s", w.Body)
	}
}
