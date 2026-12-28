package routes

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/tidert/tidert/gateway/internal/credentials"
	"github.com/tidert/tidert/gateway/internal/db/dbtest"
)

func stackHandler(t *testing.T) *AdminStackHandler {
	t.Helper()
	pool, _ := dbtest.Open(t)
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
		Objects map[string]map[string]any `json:"objects"`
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
	for label, secret := range map[string]string{
		"c1": `{"value":"sk-one"}`,
		"c2": `{"access_token":"at-two","refresh_token":"rt-two","client_id":"ci-two"}`,
	} {
		id := map[string]string{"c1": "00000000-0000-4000-8000-0000000000c1", "c2": "00000000-0000-4000-8000-0000000000c2"}[label]
		enc, err := cipher.Encrypt(secret)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.DB.Exec(ctx, `INSERT INTO gateway_credentials (id, provider_slug, label, encrypted_value, cipher_version, status, created_at, created_by, live_pool) VALUES ($1, 'p', $2, $3, 1, 'active', CURRENT_TIMESTAMP, 'admin', true)`, id, label, enc); err != nil {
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
			Label  string            `json:"label"`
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
		if strings.Join(names, ",") != want[row.Label] {
			t.Fatalf("%s lists fields %v, want %s", row.Label, names, want[row.Label])
		}
	}
}

func lockCall(h *AdminStackHandler, method, body, holder string) *httptest.ResponseRecorder {
	target := "/admin/stack/lock"
	if holder != "" {
		target += "?holder=" + holder
	}
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	if method == http.MethodPost {
		h.TakeLock(w, r)
	} else {
		h.ReleaseLock(w, r)
	}
	return w
}

func TestStackLock_OneApplyAtATimeUntilItEndsOrExpires(t *testing.T) {
	h := stackHandler(t)
	a := strings.Repeat("a", 32)
	b := strings.Repeat("b", 32)
	if w := lockCall(h, http.MethodPost, `{"holder":"`+a+`","label":"ci@runner-1","ttl_seconds":300}`, ""); w.Code != 200 {
		t.Fatalf("take: %d %s", w.Code, w.Body)
	}
	w := lockCall(h, http.MethodPost, `{"holder":"`+b+`","label":"paul@laptop","ttl_seconds":300}`, "")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"label":"ci@runner-1"`) || !strings.Contains(w.Body.String(), "expires_at") {
		t.Fatalf("second holder: %d %s", w.Code, w.Body)
	}
	if w := lockCall(h, http.MethodPost, `{"holder":"`+a+`","label":"ci@runner-1","ttl_seconds":300}`, ""); w.Code != 200 {
		t.Fatalf("renew: %d %s", w.Code, w.Body)
	}
	if w := lockCall(h, http.MethodDelete, "", b); w.Code != 204 {
		t.Fatalf("release by another: %d", w.Code)
	}
	if w := lockCall(h, http.MethodPost, `{"holder":"`+b+`","label":"paul@laptop","ttl_seconds":300}`, ""); w.Code != http.StatusConflict {
		t.Fatalf("someone else's release must not free it: %d", w.Code)
	}
	if _, err := h.DB.Exec(context.Background(), `UPDATE gateway_stack_lock SET expires_at_ns = 1`); err != nil {
		t.Fatal(err)
	}
	if w := lockCall(h, http.MethodPost, `{"holder":"`+b+`","label":"paul@laptop","ttl_seconds":300}`, ""); w.Code != 200 {
		t.Fatalf("an expired lock is taken over: %d %s", w.Code, w.Body)
	}
	if w := lockCall(h, http.MethodPost, `{"holder":"`+a+`","label":"ci@runner-1","ttl_seconds":300,"renew":true}`, ""); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "stack_lock_lost") {
		t.Fatalf("a hold taken over must not be renewed by its old holder: %d %s", w.Code, w.Body)
	}
	if w := lockCall(h, http.MethodPost, `{"holder":"`+b+`","label":"paul@laptop","ttl_seconds":300,"renew":true}`, ""); w.Code != 200 {
		t.Fatalf("renew by the holder: %d %s", w.Code, w.Body)
	}
	if w := lockCall(h, http.MethodDelete, "", b); w.Code != 204 {
		t.Fatalf("release: %d", w.Code)
	}
	if w := lockCall(h, http.MethodPost, `{"holder":"`+b+`","label":"paul@laptop","ttl_seconds":300,"renew":true}`, ""); w.Code != http.StatusConflict {
		t.Fatalf("a released hold must not come back by a renewal: %d %s", w.Code, w.Body)
	}
	if w := lockCall(h, http.MethodPost, `{"holder":"`+a+`","label":"ci@runner-1","ttl_seconds":300}`, ""); w.Code != 200 {
		t.Fatalf("free after release: %d %s", w.Code, w.Body)
	}
	for _, bad := range []string{
		`{"holder":"xyz","label":"l","ttl_seconds":300}`,
		`{"holder":"` + a + `","label":"l","ttl_seconds":5}`,
		`{"holder":"` + a + `","label":"l\nx","ttl_seconds":300}`,
	} {
		if w := lockCall(h, http.MethodPost, bad, ""); w.Code != 400 {
			t.Fatalf("%s: %d", bad, w.Code)
		}
	}
}

func TestStackApplied_KeepsAnOpenIntent(t *testing.T) {
	h := stackHandler(t)
	if w := stackCall(h, http.MethodPut, `{"objects":{"plans/pro":{"source":"aaaaaaaa","live":"bbbbbbbb","pending":true,"expected":"dddddddd"}}}`); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := stackCall(h, http.MethodGet, ""); !strings.Contains(w.Body.String(), `"pending":true`) || !strings.Contains(w.Body.String(), `"expected":"dddddddd"`) {
		t.Fatalf("%s", w.Body)
	}
	stackCall(h, http.MethodPut, `{"objects":{"plans/pro":{"source":"aaaaaaaa","live":"cccccccc"}}}`)
	if w := stackCall(h, http.MethodGet, ""); !strings.Contains(w.Body.String(), `"pending":false`) {
		t.Fatalf("%s", w.Body)
	}
}

func TestCreatePlan_BringsBackAnArchivedPlanButNeverOverwritesALiveOne(t *testing.T) {
	h := &AdminWritesHandler{AdminHandler: stackHandler(t).AdminHandler}
	call := func(method, target, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if strings.HasPrefix(target, "/admin/quota/plans/") {
			rctx := chi.NewRouteContext()
			rctx.URLParams.Add("plan_id", strings.TrimPrefix(target, "/admin/quota/plans/"))
			r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
		}
		w := httptest.NewRecorder()
		switch method {
		case http.MethodPost:
			h.CreatePlan(w, r)
		case http.MethodDelete:
			h.DeletePlan(w, r)
		}
		return w
	}
	if w := call(http.MethodPost, "/admin/quota/plans", `{"id":"pro","name":"Pro","quota_def":{"requests":{"per_day":{"limit":10,"reset":"fixed_daily"}}}}`); w.Code != 200 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if w := call(http.MethodPost, "/admin/quota/plans", `{"id":"pro","name":"Other"}`); w.Code != http.StatusConflict {
		t.Fatalf("a live plan must not be overwritten: %d %s", w.Code, w.Body)
	}
	if w := call(http.MethodDelete, "/admin/quota/plans/pro", ""); w.Code >= 300 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	w := call(http.MethodPost, "/admin/quota/plans", `{"id":"pro","name":"Pro again","quota_def":{"requests":{"per_day":{"limit":20,"reset":"fixed_daily"}}}}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"Pro again"`) || !strings.Contains(w.Body.String(), `"limit":20`) {
		t.Fatalf("recreate: %d %s", w.Code, w.Body)
	}
	var archived int
	if err := h.DB.QueryRow(context.Background(), `SELECT COUNT(*) FROM gateway_plans WHERE id='pro' AND archived_at IS NOT NULL`).Scan(&archived); err != nil || archived != 0 {
		t.Fatalf("still archived: %d %v", archived, err)
	}
}

func TestArchiveProvider_KeepsAProviderThatArchivedModelsStillNeed(t *testing.T) {
	h := &AdminWritesHandler{AdminHandler: stackHandler(t).AdminHandler}
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO gateway_providers (slug, name) VALUES ('old', 'Old'), ('empty', 'Empty')`,
		`INSERT INTO gateway_credentials (id, provider_slug, label, encrypted_value, cipher_version, status, created_at, created_by, live_pool) VALUES ('00000000-0000-4000-8000-00000000001d', 'old', 'main', '', 1, 'active', CURRENT_TIMESTAMP, 'admin', true)`,
		`INSERT INTO gateway_models (alias, provider_slug, real_model_id, archived_at) VALUES ('legacy', 'old', 'legacy-1', CURRENT_TIMESTAMP)`,
	} {
		if _, err := h.DB.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	del := func(slug string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodDelete, "/admin/providers/"+slug, nil)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("slug", slug)
		r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
		w := httptest.NewRecorder()
		h.ArchiveProvider(w, r)
		return w
	}
	if w := del("old"); w.Code != 200 || !strings.Contains(w.Body.String(), `"archived":true`) {
		t.Fatalf("provider with an archived model: %d %s", w.Code, w.Body)
	}
	var archived int
	if err := h.DB.QueryRow(ctx, `SELECT COUNT(*) FROM gateway_providers WHERE slug='old' AND archived_at IS NOT NULL`).Scan(&archived); err != nil || archived != 1 {
		t.Fatalf("not archived: %d %v", archived, err)
	}
	if w := del("empty"); w.Code != 200 || !strings.Contains(w.Body.String(), `"deleted":true`) {
		t.Fatalf("provider with no model: %d %s", w.Code, w.Body)
	}
	var disabled int
	_ = h.DB.QueryRow(ctx, `SELECT COUNT(*) FROM gateway_credentials WHERE provider_slug='old' AND status='active'`).Scan(&disabled)
	if disabled != 0 {
		t.Fatalf("%d active keys left behind an archived provider", disabled)
	}
	unarchive := httptest.NewRequest(http.MethodPost, "/admin/models/legacy/unarchive", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("alias", "legacy")
	unarchive = unarchive.WithContext(context.WithValue(unarchive.Context(), chi.RouteCtxKey, rctx))
	w := httptest.NewRecorder()
	h.UnarchiveModel(w, unarchive)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "provider_archived") {
		t.Fatalf("a model must not come back on an archived provider: %d %s", w.Code, w.Body)
	}
}

func TestArchiveProvider_RefusesWhileAnotherProvidersModelRoutesThroughIt(t *testing.T) {
	h := &AdminWritesHandler{AdminHandler: stackHandler(t).AdminHandler}
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO gateway_providers (slug, name) VALUES ('a', 'A'), ('b', 'B')`,
		`INSERT INTO gateway_credentials (id, provider_slug, label, encrypted_value, cipher_version, status, created_at, created_by, live_pool) VALUES ('00000000-0000-4000-8000-00000000000b', 'b', 'main', '', 1, 'active', CURRENT_TIMESTAMP, 'admin', true)`,
		`INSERT INTO gateway_models (alias, provider_slug, real_model_id) VALUES ('m-a', 'a', 'm')`,
		`INSERT INTO gateway_routes (id, model_alias, credential_id, priority, provider_slug, real_model_id, compat) VALUES ('00000000-0000-4000-8000-000000000001', 'm-a', '00000000-0000-4000-8000-00000000000b', 1, 'b', 'm', 'openai')`,
	} {
		if _, err := h.DB.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	r := httptest.NewRequest(http.MethodDelete, "/admin/providers/b", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("slug", "b")
	r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
	w := httptest.NewRecorder()
	h.ArchiveProvider(w, r)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "m-a") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestPutPlan_ADeletedPlanIsNotFound(t *testing.T) {
	h := &AdminWritesHandler{AdminHandler: stackHandler(t).AdminHandler}
	if _, err := h.DB.Exec(context.Background(), `INSERT INTO gateway_plans (id, name, quota_def, archived_at) VALUES ('gone', 'Gone', '{}', CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPut, "/admin/quota/plans/gone", strings.NewReader(`{"name":"Back?"}`))
	r.Header.Set("Content-Type", "application/json")
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("plan_id", "gone")
	r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
	w := httptest.NewRecorder()
	h.PutPlan(w, r)
	if w.Code != http.StatusNotFound {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestStackFence_AWriteFromAnApplyThatLostItsHoldIsRefused(t *testing.T) {
	h := stackHandler(t)
	a := strings.Repeat("a", 32)
	b := strings.Repeat("b", 32)
	reached := 0
	fenced := h.Fence(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached++ }))
	call := func(method, holder string) int {
		r := httptest.NewRequest(method, "/admin/quota/plans/pro", strings.NewReader(`{}`))
		if holder != "" {
			r.Header.Set(StackLockHeader, holder)
		}
		w := httptest.NewRecorder()
		fenced.ServeHTTP(w, r)
		return w.Code
	}
	if call(http.MethodPut, "") != 200 || reached != 1 {
		t.Fatal("a write without the header is untouched")
	}
	if code := call(http.MethodPut, a); code != http.StatusConflict {
		t.Fatalf("no hold at all: %d", code)
	}
	lockCall(h, http.MethodPost, `{"holder":"`+a+`","label":"x","ttl_seconds":300}`, "")
	if call(http.MethodPut, a) != 200 || reached != 2 {
		t.Fatal("the holder writes")
	}
	r := httptest.NewRequest(http.MethodPut, "/admin/quota/plans/pro", strings.NewReader(`{}`))
	r.Header.Set(StackLockHeader, a)
	checked := httptest.NewRecorder()
	fenced.ServeHTTP(checked, r)
	if checked.Header().Get(StackLockCheckedHeader) != "1" {
		t.Fatal("a checked write must say so, so the client knows its hold was seen")
	}
	if _, err := h.DB.Exec(context.Background(), `UPDATE gateway_stack_lock SET expires_at_ns = 1`); err != nil {
		t.Fatal(err)
	}
	lockCall(h, http.MethodPost, `{"holder":"`+b+`","label":"y","ttl_seconds":300}`, "")
	if code := call(http.MethodPut, a); code != http.StatusConflict || reached != 3 {
		t.Fatalf("the old holder must be refused once another took over: %d", code)
	}
	if call(http.MethodGet, a) != 200 {
		t.Fatal("reads are never fenced")
	}
}
