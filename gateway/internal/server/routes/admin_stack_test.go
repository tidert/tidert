package routes

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/tidert/tidert/gateway/internal/credentials"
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

func TestListCredentials_NamesEveryFieldOfAKeyAndNoValue(t *testing.T) {
	h := stackHandler(t)
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	cipher, err := credentials.NewCipher(base64.RawURLEncoding.EncodeToString(raw))
	if err != nil {
		t.Fatal(err)
	}
	h.Cipher = cipher
	ctx := context.Background()
	if _, err := h.DB.Exec(ctx, `INSERT INTO gateway_providers (slug, name) VALUES ('p', 'P')`); err != nil {
		t.Fatal(err)
	}
	for id, secret := range map[string]string{
		"c1": `{"value":"sk-one"}`,
		"c2": `{"access_token":"at-two","refresh_token":"rt-two","client_id":"ci-two"}`,
	} {
		enc, err := cipher.Encrypt(secret)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.DB.Exec(ctx, `INSERT INTO gateway_credentials (id, provider_slug, label, encrypted_value, cipher_version, status, created_at, created_by, live_pool) VALUES ($1, 'p', $1, $2, 1, 'active', CURRENT_TIMESTAMP, 'admin', true)`, id, enc); err != nil {
			t.Fatal(err)
		}
	}
	w := httptest.NewRecorder()
	h.ListCredentials(w, httptest.NewRequest(http.MethodGet, "/admin/credentials", nil))
	body := w.Body.String()
	for _, secret := range []string{"sk-one", "at-two", "rt-two", "ci-two"} {
		if strings.Contains(body, secret) {
			t.Fatalf("a key value is listed: %s", body)
		}
	}
	var got struct {
		Rows []struct {
			ID     string            `json:"id"`
			Fields map[string]string `json:"masked_fields"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || len(got.Rows) != 2 {
		t.Fatalf("%d %s", w.Code, body)
	}
	want := map[string]string{"c1": "value", "c2": "access_token,client_id,refresh_token"}
	for _, row := range got.Rows {
		names := []string{}
		for k := range row.Fields {
			names = append(names, k)
		}
		sort.Strings(names)
		if strings.Join(names, ",") != want[row.ID] {
			t.Fatalf("%s lists fields %v, want %s", row.ID, names, want[row.ID])
		}
	}
}
