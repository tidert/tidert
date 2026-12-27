import http from "node:http";
import crypto from "node:crypto";
import { spawn } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import os from "node:os";

const args = Object.fromEntries(process.argv.slice(2).map((a) => a.replace(/^--/, "").split("=")));
const BIN = args.gateway || process.env.TIDE_GATEWAY_BIN;
if (!BIN) throw new Error("pass --gateway=/path/to/tide-gateway, built with the dashboard inside");
const PORT = Number(args.port || 8130);
const MOCK = Number(args["mock-port"] || 8131);
const DAYS = Number(args.days || 60);
const TURNS_PER_DAY = Number(args.turns || 70);
const DIR = path.resolve(args.dir || path.join(os.tmpdir(), `tidert-docs-demo-${Date.now()}`));
fs.mkdirSync(DIR, { recursive: true });
const GW = `http://127.0.0.1:${PORT}`;
const ISSUER = `http://127.0.0.1:${MOCK}`;

let seed = 7;
const rnd = () => {
  seed = (seed + 0x6d2b79f5) | 0;
  let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
};
const pick = (xs) => xs[Math.floor(rnd() * xs.length)];
const between = (a, b) => a + rnd() * (b - a);
const hex = (n) => crypto.randomBytes(n).toString("hex");

const PEOPLE = [
  ["Maya Chen", "maya.chen@northwind.example"], ["Lucas Martin", "lucas@bloomshop.example"], ["Amara Okafor", "amara.okafor@heliohealth.example"],
  ["Sofia Rossi", "sofia@novatravel.example"], ["Daniel Kim", "daniel.kim@orbitfinance.example"], ["Leila Haddad", "leila@brightdesk.example"],
  ["Noah Becker", "noah.becker@northwind.example"], ["Ines Moreau", "ines@bloomshop.example"], ["Kenji Sato", "kenji.sato@heliohealth.example"],
  ["Clara Nilsson", "clara@novatravel.example"], ["Omar Diallo", "omar.diallo@orbitfinance.example"], ["Eva Novak", "eva@brightdesk.example"],
  ["Hugo Laurent", "hugo.laurent@northwind.example"], ["Priya Nair", "priya@bloomshop.example"],
];
const USERS = PEOPLE.map(([name, email], i) => ({ id: `usr_${crypto.createHash("sha256").update(email).digest("hex").slice(0, 10)}`, name, email, weight: 1 / (1 + i * 0.35) }));

const PROVIDERS = [
  { slug: "openai", name: "OpenAI" },
  { slug: "mistral", name: "Mistral" },
  { slug: "google", name: "Google" },
];
const MODELS = [
  { alias: "gpt-5", provider: "openai", in: 0.00125, out: 0.01, read: 0.000125, ms: [900, 4200] },
  { alias: "gpt-5-mini", provider: "openai", in: 0.00025, out: 0.002, read: 0.000025, ms: [500, 2200] },
  { alias: "gemini-2.5-pro", provider: "google", in: 0.00125, out: 0.01, read: 0.00031, ms: [1200, 5200] },
  { alias: "mistral-medium-3", provider: "mistral", in: 0.0004, out: 0.002, read: 0.00004, ms: [600, 2600] },
  { alias: "mistral-small-3.2", provider: "mistral", in: 0.0001, out: 0.0003, read: 0.00001, ms: [300, 1400] },
  { alias: "gemini-2.5-flash", provider: "google", in: 0.0003, out: 0.0025, read: 0.00003, ms: [400, 1800] },
];
const APPS = [
  { id: "support-assistant", models: ["gemini-2.5-pro", "mistral-medium-3"], tools: ["lookup_customer", "get_order", "search_kb", "create_refund", "send_email_draft"], share: 0.34 },
  { id: "sales-agent", models: ["gpt-5", "gpt-5-mini"], tools: ["lookup_customer", "find_calendar_slot", "send_email_draft", "web_search"], share: 0.2 },
  { id: "shop-assistant", models: ["gemini-2.5-flash"], tools: ["search_catalog", "get_order", "update_cart"], share: 0.18 },
  { id: "ops-copilot", models: ["gpt-5", "gemini-2.5-pro"], tools: ["query_metrics", "list_incidents", "search_runbook"], share: 0.12 },
  { id: "docs-helper", models: ["gpt-5-mini", "gemini-2.5-flash"], tools: ["search_kb"], share: 0.1 },
  { id: "billing-agent", models: ["mistral-small-3.2"], tools: ["get_invoice", "create_refund"], share: 0.06 },
];
const TOOL_FAIL = {
  "get_order": [0.05, '{"code":"timeout","message":"orders service did not answer in 10 s"}'],
  "create_refund": [0.08, '{"code":"approval_denied","message":"the refund was refused by a reviewer"}'],
  "web_search": [0.04, '{"code":"rate_limited","message":"search provider returned 429"}'],
  "find_calendar_slot": [0.03, '{"code":"not_found","message":"no calendar for this user"}'],
  "query_metrics": [0.02, '{"code":"bad_query","message":"unknown metric p99_latency"}'],
};
const TALK = [
  ["Where is my order? It was supposed to arrive yesterday.", "Your order shipped yesterday and should arrive on Thursday. I sent you the tracking link by email."],
  ["Can you move my booking to next Friday?", "Done: the booking is now on Friday at 10:00, and the confirmation is in your inbox."],
  ["I was charged twice for the same invoice.", "I found the duplicate charge on invoice INV-2291 and prepared a refund of $49.00; it is waiting for approval."],
  ["What does the Pro plan include?", "Pro includes 10 seats, priority support and SSO. It is $49 per seat per month, billed yearly."],
  ["Find a 30 minute slot with the design team next week.", "Tuesday at 14:00 works for everyone on the design team. I sent the invitation."],
  ["Summarize yesterday's incidents.", "Two incidents yesterday: checkout latency from 09:12 to 09:40, fixed by a rollback, and a failed nightly export, rerun at 06:00."],
  ["Do you have this jacket in a medium?", "Yes, the jacket is in stock in medium in navy and olive. I added the navy one to your cart."],
  ["How do I rotate an API key?", "Open API Keys, choose the key, then Rotate: the new key works at once and the old one stops after the grace period."],
  ["Draft a follow-up email to the customer from this morning.", "Here is a draft that thanks them for the call, confirms the new delivery date and lists the two open questions."],
  ["Why did the checkout error rate go up?", "The payment provider returned timeouts between 09:12 and 09:40; errors went back to normal after the rollback."],
  ["Can I get a refund for the last order?", "Your last order is within the 30-day window. I prepared the refund; you will get it in 3 to 5 business days."],
  ["Which plan fits a team of twelve?", "Pro fits a team of twelve: 10 seats included and 2 more at $49 each per month."],
];
const b64u = (b) => Buffer.from(b).toString("base64url");
const { privateKey, publicKey } = crypto.generateKeyPairSync("rsa", { modulusLength: 2048 });
const jwk = { ...publicKey.export({ format: "jwk" }), kid: "docs-demo", alg: "RS256", use: "sig" };
function jwt(user) {
  const now = Math.floor(Date.now() / 1000);
  const head = b64u(JSON.stringify({ alg: "RS256", typ: "JWT", kid: "docs-demo" }));
  const body = b64u(JSON.stringify({ iss: ISSUER, sub: user.id, email: user.email, name: user.name, iat: now, exp: now + 6 * 3600 }));
  const sig = crypto.sign("RSA-SHA256", Buffer.from(`${head}.${body}`), privateKey);
  return `${head}.${body}.${b64u(sig)}`;
}

const mock = http.createServer((req, res) => {
  const send = (code, obj) => { res.writeHead(code, { "content-type": "application/json" }); res.end(JSON.stringify(obj)); };
  if (req.url === "/.well-known/jwks.json") return send(200, { keys: [jwk] });
  if (req.url === "/.well-known/openid-configuration") return send(200, { issuer: ISSUER, jwks_uri: `${ISSUER}/.well-known/jwks.json` });
  const m = req.url.match(/^\/(\w+)\/v1\/(models|chat\/completions)/);
  if (!m) return send(404, { error: { message: "not found" } });
  if (m[2] === "models") return send(200, { object: "list", data: MODELS.filter((x) => x.provider === m[1]).map((x) => ({ id: x.alias, object: "model", owned_by: m[1] })) });
  let raw = "";
  req.on("data", (c) => (raw += c));
  req.on("end", async () => {
    const body = JSON.parse(raw || "{}");
    const plan = body.demo_plan ?? {};
    const timing = plan.live ? MODELS.find((m) => m.alias === body.model) : null;
    if (timing) await new Promise((r) => setTimeout(r, Math.round(between(...timing.ms))));
    if (plan.fail) return send(plan.fail, { error: { type: plan.fail === 429 ? "rate_limit_error" : "server_error", message: plan.fail === 429 ? "Rate limit reached for requests per minute" : "The server had an error while processing your request" } });
    const prompt = plan.prompt ?? 1200, cached = plan.cached ?? 0, out = plan.out ?? 180;
    const message = plan.tool
      ? { role: "assistant", content: null, tool_calls: [{ id: plan.call, type: "function", function: { name: plan.tool, arguments: plan.args } }] }
      : { role: "assistant", content: plan.answer };
    send(200, {
      id: `chatcmpl-${hex(8)}`, object: "chat.completion", created: Math.floor(Date.now() / 1000), model: body.model,
      choices: [{ index: 0, message, finish_reason: plan.tool ? "tool_calls" : "stop" }],
      usage: { prompt_tokens: prompt, completion_tokens: out, total_tokens: prompt + out, prompt_tokens_details: { cached_tokens: cached } },
    });
  });
});
await new Promise((r) => mock.listen(MOCK, "127.0.0.1", r));

const SERVE = Boolean(args.serve);
const keysFile = path.join(DIR, "keys.json");
if (SERVE && !fs.existsSync(keysFile)) throw new Error(`--serve needs a folder seeded by this script: ${keysFile} is missing`);
const { admin: ADMIN, master: MASTER } = SERVE ? JSON.parse(fs.readFileSync(keysFile, "utf8")) : { admin: hex(32), master: hex(32) };
if (!SERVE) fs.writeFileSync(keysFile, JSON.stringify({ admin: ADMIN, master: MASTER }), { mode: 0o600 });
const env = {
  ...process.env,
  TIDE_GATEWAY_ADDR: `127.0.0.1:${PORT}`,
  TIDE_GATEWAY_ADMIN_KEY: ADMIN,
  TIDE_GATEWAY_MASTER_KEY: MASTER,
  TIDE_GATEWAY_DATABASE_URL: `sqlite:${path.join(DIR, "gateway.db")}`,
  TIDE_GATEWAY_SETUP_DATABASE_FILE: path.join(DIR, "gateway.db"),
  TIDE_GATEWAY_AUTH_ISSUERS: JSON.stringify([{ issuer: ISSUER, jwks_url: `${ISSUER}/.well-known/jwks.json` }]),
  TIDE_GATEWAY_ALLOW_LOOPBACK: "1",
  TIDE_GATEWAY_TRACES_CONTENT: "true",
  TIDE_GATEWAY_TRACES_RETENTION_DAYS: String(DAYS + 5),
  TIDE_GATEWAY_USER_RPS: "1000",
  TIDE_GATEWAY_USER_BURST: "2000",
  TIDE_GATEWAY_PREAUTH_IP_RPS: "1000",
  TIDE_GATEWAY_TRACES_BATCH: "100",
  TIDE_GATEWAY_PREAUTH_IP_BURST: "2000",
  TIDE_GATEWAY_LOG_LEVEL: "warn",
};
let gw;
process.on("exit", () => gw?.kill("SIGTERM"));
for (const sig of ["SIGINT", "SIGTERM"]) process.on(sig, () => process.exit(130));
function startGateway() {
  gw = spawn(BIN, [], { env, stdio: ["ignore", fs.openSync(path.join(DIR, "gateway.log"), "a"), fs.openSync(path.join(DIR, "gateway.log"), "a")] });
}
async function waitUp() {
  for (let i = 0; i < 120; i++) {
    try { if ((await fetch(`${GW}/healthz`)).ok) return; } catch {}
    await new Promise((r) => setTimeout(r, 500));
  }
  throw new Error(`the gateway did not start, see ${DIR}/gateway.log`);
}
async function call(method, p, body, token = ADMIN, headers = {}, tolerate = false) {
  let r, text;
  for (let attempt = 0; ; attempt++) {
    r = await fetch(GW + p, { method, headers: { authorization: `Bearer ${token}`, "content-type": "application/json", ...headers }, body: body === undefined ? undefined : JSON.stringify(body) });
    text = await r.text();
    if (r.status !== 429 || !text.includes("ip_rate_limit") || attempt > 20) break;
    await new Promise((res) => setTimeout(res, 500 * (attempt + 1)));
  }
  if (!r.ok && !tolerate) throw new Error(`${method} ${p} → ${r.status} ${text.slice(0, 300)}`);
  return text ? JSON.parse(text) : null;
}

startGateway();
await waitUp();

const optional = async (what, fn) => { try { return await fn(); } catch (e) { console.log(`  skipped ${what}: ${e.message.slice(0, 200)}`); } };
if (!SERVE) {
const creds = {};
for (const p of PROVIDERS) {
  await call("POST", "/admin/providers", { slug: p.slug, name: p.name, base_url: `${ISSUER}/${p.slug}/v1`, compat: "openai", auth_type: "api_key" });
  creds[p.slug] = await call("POST", "/admin/credentials", { provider_slug: p.slug, label: "production", raw_value: `demo-${p.slug}-${hex(12)}`, category: "pro" });
}
creds.backup = await optional("backup key", () => call("POST", "/admin/credentials", { provider_slug: "openai", label: "backup", raw_value: `demo-openai-${hex(12)}`, category: "free" }));
await optional("plans", async () => {
  await call("POST", "/admin/quota/plans", { id: "starter", name: "Starter", description: "Every new user.", is_default: true, quota_def: { requests: { per_day: 2000 }, cost_usd: { per_month: 40 } } });
  await call("POST", "/admin/quota/plans", { id: "pro", name: "Pro", description: "Teams that rely on the assistant every day.", quota_def: { requests: { per_minute: 120, per_day: 20000 }, cost_usd: { per_month: 400 } } });
  await call("POST", "/admin/quota/plans", { id: "enterprise", name: "Enterprise", description: "Custom limits, billed on usage.", quota_def: { cost_usd: { per_month: 5000 } } });
});
for (const m of MODELS) {
  await call("POST", "/admin/models", { alias: m.alias, provider_slug: m.provider, real_model_id: m.alias, cost_per_1k_input_tokens: m.in, cost_per_1k_output_tokens: m.out, cost_per_1k_cache_read_tokens: m.read, max_context_tokens: 200000 });
}
await optional("fallback route", () => call("POST", "/admin/routes", { model_alias: "gemini-2.5-pro", credential_id: creds.openai.id, priority: 2, provider_slug: "openai", real_model_id: "gpt-5" }));
await optional("backup route", () => creds.backup && call("POST", "/admin/routes", { model_alias: "gpt-5", credential_id: creds.backup.id, priority: 2, provider_slug: "openai", real_model_id: "gpt-5" }));
await optional("cost cap", () => call("PUT", "/admin/cost-cap", { cap_usd: 300, period: "month" }));
await optional("alert channel and rules", async () => {
  const ch = await call("POST", "/admin/alerts/channels", { name: "Ops channel", kind: "slack", target: "#ops-alerts", secret: "https://hooks.slack.com/services/T000/B000/demo" });
  await call("POST", "/admin/alerts/rules", { name: "Failures on support", kind: "failures", threshold: 5, window_minutes: 15, channel_id: ch.id, repeat_minutes: 60, app_id: "support-assistant" });
  await call("POST", "/admin/alerts/rules", { name: "Spend spike", kind: "cost", threshold: 25, window_minutes: 60, channel_id: ch.id, repeat_minutes: 120, app_id: "" });
});
console.log("configured providers and models");
}

const DAY = 86400000;
const today = new Date(); today.setUTCHours(0, 0, 0, 0);
const turns = [];
for (let d = DAYS - 1; d >= 0; d--) {
  const date = today.getTime() - d * DAY;
  const weekday = new Date(date).getUTCDay();
  const growth = 0.6 + 0.4 * ((DAYS - d) / DAYS);
  const n = Math.round(TURNS_PER_DAY * growth * (weekday === 0 || weekday === 6 ? 0.45 : 1) * between(0.8, 1.2));
  for (let i = 0; i < n; i++) {
    const hour = Math.min(22, Math.max(7, 13 + (rnd() + rnd() + rnd() - 1.5) * 6));
    turns.push({ at: date + hour * 3600000 + rnd() * 3600000, day: DAYS - 1 - d });
  }
}
turns.sort((a, b) => a.at - b.at);
const now = Date.now();
const kept = turns.filter((t) => t.at < now - 10 * 60000);

const sessions = new Map();
function sessionFor(user, app, at) {
  const key = `${user.id}|${app.id}`;
  const s = sessions.get(key);
  if (s && at - s.last < 40 * 60000 && s.turns < 8) { s.last = at; s.turns++; return s; }
  const n = { id: `sess_${hex(6)}`, last: at, turns: 1, experiment: rnd() < 0.12 ? pick(["baseline", "tree-on"]) : null };
  sessions.set(key, n);
  return n;
}
const pickUser = () => { const total = USERS.reduce((s, u) => s + u.weight, 0); let r = rnd() * total; for (const u of USERS) if ((r -= u.weight) <= 0) return u; return USERS[0]; };
const pickApp = () => { let r = rnd(); for (const a of APPS) if ((r -= a.share) <= 0) return a; return APPS[0]; };

const plans = [];
for (const t of kept) {
  const user = pickUser(), app = pickApp(), session = sessionFor(user, app, t.at);
  const version = t.day < DAYS - 12 ? "1.4.0" : "1.5.0";
  const alias = pick(app.models);
  const model = MODELS.find((m) => m.alias === alias);
  const steps = [];
  const nTools = Math.floor(between(0, Math.min(3, app.tools.length) + 1));
  let clock = t.at + between(50, 300);
  let context = Math.round(between(1500, 6000));
  for (let i = 0; i <= nTools; i++) {
    const tool = i < nTools ? pick(app.tools) : null;
    const ms = Math.round(between(...model.ms));
    const failModel = rnd() < (model.provider === "mistral" ? 0.02 : 0.006) ? (rnd() < 0.7 ? 429 : 500) : 0;
    const cachedShare = version === "1.5.0" ? between(0.55, 0.8) : between(0.15, 0.4);
    steps.push({ kind: "model", start: clock, ms, plan: { prompt: context, cached: Math.round(context * cachedShare), out: tool ? Math.round(between(40, 120)) : Math.round(between(120, 420)), tool, fail: failModel } });
    clock += ms + between(20, 120);
    if (failModel) break;
    if (tool) {
      const tms = Math.round(tool === "web_search" ? between(700, 2600) : between(60, 900));
      const [rate, err] = TOOL_FAIL[tool] ?? [0.01, '{"code":"internal","message":"tool returned an unexpected error"}'];
      steps.push({ kind: "tool", name: tool, start: clock, ms: tms, error: rnd() < rate ? err : null });
      clock += tms + between(20, 120);
      context += Math.round(between(300, 1800));
    }
  }
  plans.push({ ...t, user, app, session, version, model, steps, end: clock, trace: hex(16), root: hex(8), run: `run_${hex(6)}`, talk: pick(TALK) });
}
console.log(`sending ${plans.length} turns, ${plans.reduce((n, p) => n + p.steps.filter((s) => s.kind === "model").length, 0)} model calls`);

const argsFor = (tool) => ({
  "lookup_customer": { email: "customer@example.com" }, "get_order": { order_id: "48213" }, "search_kb": { query: "refund policy" },
  "create_refund": { order_id: "48213", amount: 49 }, "send_email_draft": { to: "customer@example.com", subject: "Your order" },
  "find_calendar_slot": { attendees: ["design"], minutes: 30 }, "web_search": { query: "pricing comparison" }, "search_catalog": { query: "jacket medium" },
  "update_cart": { sku: "JKT-NVY-M", quantity: 1 }, "query_metrics": { metric: "checkout_error_rate", since: "24h" }, "list_incidents": { since: "yesterday" },
  "search_runbook": { query: "checkout latency" }, "get_invoice": { invoice_id: "INV-2291" },
}[tool] ?? {});
const resultFor = (tool) => ({
  "lookup_customer": { id: "cus_8812", plan: "Pro", since: "2025-03-02" }, "get_order": { status: "shipped", eta: "Thursday" }, "search_kb": { results: 3 },
  "create_refund": { status: "pending_approval" }, "send_email_draft": { status: "drafted" }, "find_calendar_slot": { slot: "Tuesday 14:00" },
  "web_search": { results: 8 }, "search_catalog": { results: 2, in_stock: true }, "update_cart": { items: 1 }, "query_metrics": { points: 96 },
  "list_incidents": { count: 2 }, "search_runbook": { results: 1 }, "get_invoice": { status: "paid", paid_at: "2026-12-12" },
}[tool] ?? { ok: true });
const tokens = new Map(USERS.map((u) => [u.id, jwt(u)]));
if (!SERVE) await optional("api keys", async () => {
  await call("POST", "/v1/api-keys", { name: "production backend", scopes: ["chat:write", "models:read"], expires_days: 365 });
  await call("POST", "/v1/api-keys", { name: "staging", scopes: ["chat:write", "models:read"], expires_days: 90 });
  await call("POST", "/v1/api-keys", { name: "analytics export", scopes: ["usage:read"], expires_days: 365 });
  for (const u of USERS.slice(0, 4)) await call("POST", "/v1/api-keys", { name: `${u.name.split(" ")[0].toLowerCase()} laptop`, scopes: ["chat:write"], expires_days: 30 }, tokens.get(u.id));
});
const ns = (ms) => String(Math.round(ms * 1e6));
const attr = (k, v) => ({ key: k, value: typeof v === "number" ? { intValue: String(v) } : { stringValue: String(v) } });
async function sendTurn(p) {
  const token = tokens.get(p.user.id);
  const base = { "X-Runtime-App-Id": p.app.id, "X-Runtime-Session-Id": p.session.id, "X-Runtime-Run-Id": p.run, "X-Runtime-Agent-Id": p.app.id, "X-Runtime-Version": p.version };
  if (p.session.experiment) Object.assign(base, { "X-Runtime-Experiment": "memory-tree", "X-Runtime-Variant": p.session.experiment });
  const messages = [{ role: "system", content: `You are ${p.app.id}. Answer briefly and use the tools you are given.` }, { role: "user", content: p.talk[0] }];
  for (let i = 0; i < p.steps.length; i++) {
    const s = p.steps[i];
    if (s.kind !== "model") continue;
    const plan = { ...s.plan, answer: p.talk[1], call: `call_${hex(6)}`, args: JSON.stringify(argsFor(s.plan.tool)) };
    await call("POST", "/v1/chat/completions", { model: p.model.alias, messages: [...messages], demo_plan: plan }, token, { ...base, traceparent: `00-${p.trace}-${p.root}-01` }, true);
    const next = p.steps[i + 1];
    if (plan.tool && next?.kind === "tool") {
      messages.push({ role: "assistant", content: null, tool_calls: [{ id: plan.call, type: "function", function: { name: plan.tool, arguments: plan.args } }] });
      messages.push({ role: "tool", tool_call_id: plan.call, content: next.error ?? JSON.stringify(resultFor(plan.tool)) });
    }
  }
  const spans = [{
    traceId: p.trace, spanId: p.root, name: "agent turn", kind: 1, startTimeUnixNano: ns(p.at), endTimeUnixNano: ns(p.end),
    attributes: [attr("tide.app_id", p.app.id), attr("tide.session_id", p.session.id), attr("tide.user_id", p.user.id), attr("tide.agent_id", p.app.id), attr("tide.turn.status", "done")],
    status: { code: 1 },
  }];
  for (const s of p.steps) {
    if (s.kind !== "tool") continue;
    spans.push({
      traceId: p.trace, spanId: hex(8), parentSpanId: p.root, name: `tool ${s.name}`, kind: 1, startTimeUnixNano: ns(s.start), endTimeUnixNano: ns(s.start + s.ms),
      attributes: [attr("tide.tool.name", s.name), attr("tide.app_id", p.app.id), attr("tide.session_id", p.session.id), attr("tide.user_id", p.user.id), ...(s.error ? [attr("error.type", "tool_error")] : [])],
      status: s.error ? { code: 2, message: s.error } : { code: 1 },
    });
  }
  await call("POST", "/v1/traces", { resourceSpans: [{ resource: { attributes: [attr("service.name", p.app.id)] }, scopeSpans: [{ scope: { name: "tide" }, spans }] }] }, token);
}

if (!SERVE) for (const [i, u] of USERS.entries()) if (i % 3 === 0) await optional("plan of a user", () => call("PUT", `/admin/quota/users/${u.id}`, { plan_id: i === 0 ? "enterprise" : "pro" }));
if (!SERVE) {
let done = 0;
const queue = [...plans];
await Promise.all(Array.from({ length: Number(args.workers || 4) }, async () => {
  while (queue.length) {
    const p = queue.shift();
    await sendTurn(p);
    if (++done % 250 === 0) console.log(`  ${done}/${plans.length}`);
  }
}));
await new Promise((r) => setTimeout(r, 4000));
gw.kill("SIGTERM");
await new Promise((r) => gw.on("exit", r));

const { DatabaseSync } = await import("node:sqlite");
const db = new DatabaseSync(path.join(DIR, "gateway.db"));
const count = (sql) => Number(db.prepare(sql).get().n);
const stored = { turns: count("SELECT COUNT(*) n FROM gateway_trace_spans WHERE name = 'agent turn'"), spans: count("SELECT COUNT(*) n FROM gateway_trace_spans WHERE name LIKE 'chat %'"), calls: count("SELECT COUNT(*) n FROM gateway_usage_events") };
if (stored.turns < plans.length || stored.spans < stored.calls) throw new Error(`the gateway kept ${stored.turns}/${plans.length} turns and ${stored.spans}/${stored.calls} model spans: send more slowly (--workers=2)`);
const iso = (ms) => new Date(ms).toISOString();
const usageOf = db.prepare("SELECT id FROM gateway_usage_events WHERE run_id = ? ORDER BY id");
const setUsage = db.prepare("UPDATE gateway_usage_events SET created_at = ?, latency_ms = ?, latency_ns = ?, first_token_ns = NULL WHERE id = ?");
const spansOf = db.prepare("SELECT span_id, start_ns FROM gateway_trace_spans WHERE trace_id = ? AND name LIKE 'chat %' ORDER BY start_ns");
spansOf.setReadBigInts(true);
const setSpan = db.prepare("UPDATE gateway_trace_spans SET start_ns = ?, end_ns = ? WHERE trace_id = ? AND span_id = ?");
const contentOf = db.prepare("SELECT input FROM gateway_trace_content WHERE trace_id = ? AND span_id = ?");
const setContent = db.prepare("UPDATE gateway_trace_content SET start_ns = ?, input = ?, input_bytes = ? WHERE trace_id = ? AND span_id = ?");
const big = (ms) => BigInt(Math.round(ms)) * 1000000n;
db.exec("BEGIN");
for (const p of plans) {
  const calls = p.steps.filter((s) => s.kind === "model");
  usageOf.all(p.run).forEach((row, i) => calls[i] && setUsage.run(iso(calls[i].start + calls[i].ms), calls[i].ms, calls[i].ms * 1000000, row.id));
  spansOf.all(p.trace).forEach((row, i) => {
    const c = calls[i];
    if (!c) return;
    setSpan.run(big(c.start), big(c.start + c.ms), p.trace, row.span_id);
    const content = contentOf.get(p.trace, row.span_id);
    if (content) {
      const input = JSON.parse(content.input);
      delete input.demo_plan;
      const text = JSON.stringify(input);
      setContent.run(big(c.start), text, Buffer.byteLength(text), p.trace, row.span_id);
    }
  });
}
db.exec(`UPDATE gateway_users SET first_seen_at = (SELECT MIN(created_at) FROM gateway_usage_events e WHERE e.user_id = gateway_users.user_id), last_seen_at = (SELECT MAX(created_at) FROM gateway_usage_events e WHERE e.user_id = gateway_users.user_id) WHERE EXISTS (SELECT 1 FROM gateway_usage_events e WHERE e.user_id = gateway_users.user_id)`);
db.exec("COMMIT");
db.close();
console.log("moved every call to its day");
const yesterday = plans.filter((p) => p.day === DAYS - 2);
const rich = (p) => p.steps.filter((x) => x.kind === "tool").length * 2 + (p.steps.some((x) => x.error) ? 3 : 0) + (p.app.id === "support-assistant" ? 1 : 0);
const showcase = [...yesterday].sort((a, b) => rich(b) - rich(a))[0];
const longest = [...plans].filter((p) => p.day >= DAYS - 3).sort((a, b) => b.session.turns - a.session.turns)[0];
fs.writeFileSync(path.join(DIR, "showcase.json"), JSON.stringify({ trace: showcase.trace, session: longest.session.id, user: USERS[0].id }));

startGateway();
await waitUp();
await call("POST", "/admin/setup/finish", { skipped: false });
}
const code = (await call("POST", "/admin/local-sign-in/codes", {})).code;
console.log(JSON.stringify({ dir: DIR, dashboard: `${GW}/dashboard/`, signIn: `${GW}/dashboard/#code=${code}` }));

const live = async () => {
  const t = { at: Date.now(), day: DAYS - 1 };
  const user = pickUser(), app = pickApp();
  const alias = pick(app.models);
  const model = MODELS.find((m) => m.alias === alias);
  const steps = [{ kind: "model", start: t.at, ms: 0, plan: { prompt: Math.round(between(2000, 6000)), cached: 1500, out: 200, tool: null, fail: 0, live: true } }];
  await sendTurn({ ...t, user, app, session: sessionFor(user, app, t.at), version: "1.5.0", model, steps, end: t.at + 1500, trace: hex(16), root: hex(8), run: `run_${hex(6)}`, talk: pick(TALK) }).catch(() => {});
};
setInterval(live, Number(args.live || 3000));
