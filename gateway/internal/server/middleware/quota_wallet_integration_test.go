//go:build integration

// Full HTTP-wiring test for the overage wallet: a real Postgres + a real
// quota.Engine driven through RequireQuota, asserting the three outcomes an
// operator cares about:
//   - plan breached, no wallet        → 429 (unchanged legacy behaviour)
//   - plan breached, wallet has cash   → 200 AND the request is tagged overage
//     (so the recorder debits the wallet)
//   - under the plan                   → 200, NOT tagged (cash untouched)
//
//	go test -tags=integration -v ./internal/server/middleware/ -run TestIntegration_WalletGate -timeout 5m
//
// Requires Docker. No production code is modified or seamed for this test.

package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/gateway/internal/auth"
	"github.com/fluxrt/fluxrt/gateway/internal/db"
	"github.com/fluxrt/fluxrt/gateway/internal/db/dbtest"
	"github.com/fluxrt/fluxrt/gateway/internal/quota"
)

func newGatePool(t *testing.T) (*db.Pool, context.Context) {
	return dbtest.Open(t)
}

func TestIntegration_WalletGate(t *testing.T) {
	pool, ctx := newGatePool(t)

	// Plan caps tokens_total at 1000 per_cycle (the paying-user budget window).
	if _, err := pool.Exec(ctx, `
		INSERT INTO gateway_plans (id, name, is_default, quota_def)
		VALUES ('pro','Pro',true,'{"tokens_total":{"per_cycle":{"limit":1000}}}'::jsonb)
	`); err != nil {
		t.Fatalf("seed plan: %v", err)
	}
	uid := "user-gate"
	if _, err := pool.Exec(ctx,
		`INSERT INTO gateway_user_plans (user_id, plan_id) VALUES ($1,'pro')`, uid); err != nil {
		t.Fatalf("seed user plan: %v", err)
	}

	reg := quota.NewRegistry(pool, time.Second, time.Second)
	if err := reg.ReloadPlans(ctx); err != nil {
		t.Fatalf("reload plans: %v", err)
	}
	eng := quota.NewEngine(pool, reg)

	// A next handler that records whether it ran and whether the request was
	// tagged as overage-served.
	var served bool
	var taggedOverage bool
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served = true
		taggedOverage = quota.IsOverageMode(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	handler := RequireQuota(eng, nil)(next)

	doReq := func() *httptest.ResponseRecorder {
		served, taggedOverage = false, false
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		req = req.WithContext(auth.WithPrincipal(req.Context(), &auth.Principal{UserID: uid}))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// Case C: under the plan → pass, NOT tagged, wallet untouched.
	eng.Record(uid, []quota.Increment{{Metric: "tokens_total", Delta: 500}})
	if rec := doReq(); rec.Code != http.StatusOK || !served || taggedOverage {
		t.Fatalf("under plan: code=%d served=%v tagged=%v (want 200/true/false)", rec.Code, served, taggedOverage)
	}

	// Push over the per_cycle cap.
	eng.Record(uid, []quota.Increment{{Metric: "tokens_total", Delta: 600}}) // total 1100 > 1000

	// Case A: over plan, no wallet → 429, next NOT served.
	if rec := doReq(); rec.Code != http.StatusTooManyRequests || served {
		t.Fatalf("over plan no wallet: code=%d served=%v (want 429/false)", rec.Code, served)
	}

	// Case B: credit the wallet → 200 AND tagged overage so the recorder debits.
	// (SetOverageBalance mirrors what CreditUserWallet does after the DB write.)
	eng.SetOverageBalance(uid, 5.0)
	// The sticky block from Case A must be cleared, exactly as the admin credit
	// path does via invalidateUserQuota.
	eng.ClearBlock(uid)
	if rec := doReq(); rec.Code != http.StatusOK || !served || !taggedOverage {
		t.Fatalf("over plan with wallet: code=%d served=%v tagged=%v (want 200/true/true)", rec.Code, served, taggedOverage)
	}
}
