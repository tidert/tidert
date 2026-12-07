package functions

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeDB struct {
	got    []any
	claims map[string]any
}

func (f *fakeDB) SetClaims(_ context.Context, user string, claims map[string]any) error {
	f.claims = map[string]any{"user": user, "claims": claims}
	return nil
}

func (f *fakeDB) Plan(_ context.Context, user, op, plan string, _ *time.Time) (any, error) {
	f.claims = map[string]any{"user": user, "op": op, "plan": plan}
	return map[string]any{"plan": plan}, nil
}

func (f *fakeDB) DB(_ context.Context, sql string, params []any) (any, error) {
	f.got = append([]any{sql}, params...)
	return []map[string]any{{"id": 1, "total": 42}}, nil
}

func app(t *testing.T, files map[string]string) string {
	t.Helper()
	if _, err := bunPath(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, Dir), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, Dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const refund = `export default defineTool({
  description: "Refund an order.",
  params: { order: { type: "string", description: "Order number" }, amount: "number", note: { type: "string", optional: true } },
  confirm: true,
  timeout: 10,
  async run({ order, amount }, ctx) {
    console.log("refunding", order);
    const rows = await ctx.db.query("SELECT * FROM orders WHERE id = ?", [order]);
    return { order, amount, doubled: amount * 2, key: ctx.secrets.API_KEY, rows, user: ctx.user.id };
  },
});
`

func TestDescribeAndRun(t *testing.T) {
	dir := app(t, map[string]string{
		"refund_order.ts": refund,
		"broken.ts":       "export default { nope: true }",
		"_helper.ts":      "export const x = 1",
		"types.d.ts":      "declare const x: number",
	})
	specs := Describe(context.Background(), dir)
	if len(specs) != 2 {
		t.Fatalf("helpers and type files are not functions: %+v", specs)
	}
	var s, broken Spec
	for _, sp := range specs {
		if sp.Name == "refund_order" {
			s = sp
		} else {
			broken = sp
		}
	}
	if s.Error != "" || s.Description != "Refund an order." || !s.Confirm || s.Timeout != 10*time.Second {
		t.Fatalf("declaration: %+v", s)
	}
	req, _ := s.Parameters["required"].([]any)
	if len(req) != 2 {
		t.Fatalf("note is optional, order and amount required: %v", s.Parameters)
	}
	if broken.Error == "" {
		t.Fatal("a file without defineTool reports an error")
	}

	db := &fakeDB{}
	res := Run(context.Background(), dir, "refund_order", map[string]any{"order": "A-1", "amount": "12.5"},
		Call{AppID: "acme", UserID: "u1", Secrets: map[string]string{"API_KEY": "k"}}, db, 0)
	if res.Error != "" {
		t.Fatalf("run: %s", res.Error)
	}
	out := res.Output.(map[string]any)
	if out["doubled"] != 25.0 || out["key"] != "k" || out["user"] != "u1" {
		t.Fatalf("output: %v", out)
	}
	if len(db.got) != 2 || db.got[0] != "SELECT * FROM orders WHERE id = ?" || db.got[1] != "A-1" {
		t.Fatalf("db request: %v", db.got)
	}
	if len(res.Logs) != 1 || !strings.Contains(res.Logs[0].Text, "refunding A-1") {
		t.Fatalf("logs: %+v", res.Logs)
	}

	if res := Run(context.Background(), dir, "refund_order", map[string]any{"amount": 1}, Call{}, db, 0); !strings.Contains(res.Error, `missing "order"`) {
		t.Fatalf("missing param: %+v", res)
	}
	if res := Run(context.Background(), dir, "../etc/passwd", nil, Call{}, nil, 0); res.Error == "" {
		t.Fatal("names are checked")
	}
}

func TestErrorsAndTimeout(t *testing.T) {
	dir := app(t, map[string]string{
		"fails.ts": `export default defineTool({ description: "x", async run() { throw new Error("out of stock"); } });`,
		"slow.ts":  `export default defineTool({ description: "x", async run() { await new Promise(r => setTimeout(r, 10000)); return 1; } });`,
		"nodb.ts":  `export default defineTool({ description: "x", async run(_, ctx) { return ctx.db.query("SELECT 1"); } });`,
	})
	if res := Run(context.Background(), dir, "fails", nil, Call{}, nil, 0); res.Error != "out of stock" {
		t.Fatalf("thrown error is what the agent reads: %+v", res)
	}
	start := time.Now()
	if res := Run(context.Background(), dir, "slow", nil, Call{}, nil, 1500*time.Millisecond); res.Error == "" || time.Since(start) > 6*time.Second {
		t.Fatalf("timeout stops it: %+v after %s", res, time.Since(start))
	}
	if res := Run(context.Background(), dir, "nodb", nil, Call{}, nil, 0); !strings.Contains(res.Error, "no database") {
		t.Fatalf("db without host: %+v", res)
	}
}

func TestAFunctionKnowsWhoSignedInAndLabelsAccounts(t *testing.T) {
	dir := app(t, map[string]string{"promote.ts": `export default defineTool({
  description: "Make the person a merchant.",
  async run(_a, ctx) {
    await ctx.auth.setClaims(ctx.user.id, { merchant: true });
    return { id: ctx.user.id, email: ctx.user.email, before: ctx.user.claims };
  },
});`})
	host := &fakeDB{}
	res := Run(context.Background(), dir, "promote", nil, Call{UserID: "eu_1", Profile: map[string]any{"email": "a@b.co", "claims": map[string]any{"vip": true}}}, host, 0)
	if res.Error != "" {
		t.Fatal(res.Error)
	}
	out, _ := json.Marshal(res.Output)
	if string(out) != `{"before":{"vip":true},"email":"a@b.co","id":"eu_1"}` {
		t.Fatalf("ctx.user: %s", out)
	}
	if host.claims["user"] != "eu_1" || host.claims["claims"].(map[string]any)["merchant"] != true {
		t.Fatalf("claims: %+v", host.claims)
	}
}

func TestATooLargeAnswerFailsAtOnce(t *testing.T) {
	dir := app(t, map[string]string{"big.ts": `export default defineTool({
  description: "Returns too much.",
  async run() { return "x".repeat(3 * 1024 * 1024); },
});`})
	start := time.Now()
	res := Run(context.Background(), dir, "big", nil, Call{}, &fakeDB{}, 20*time.Second)
	if !strings.Contains(res.Error, "too large") {
		t.Fatalf("error: %q", res.Error)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("waited for the deadline: %s", time.Since(start))
	}
}
