// Runs one function of an app, inside the sandbox, under Bun.
//
// stdin, one JSON per line: first the job
//   { mode: "describe" | "run", file, args?, ctx?: { app, user, session, secrets } }
// then the replies to this script's requests: { reply: id, ok, result?, error? }.
// stdout, one JSON per line: { log }, { request: { id, op, ... } }, and last
// { done: true, result } or { done: true, error }.
import { pathToFileURL } from "node:url";

// Writes go out in order and are awaited before exiting: a large answer
// must not be cut short by process.exit.
let written = Promise.resolve();
const out = (msg) => {
  const line = JSON.stringify(msg) + "\n";
  written = written.then(() => Bun.write(Bun.stdout, line)).catch(() => {});
};
const exit = () => written.then(() => process.exit(0));

const fmt = (args) => args.map((a) => (typeof a === "string" ? a : safeJSON(a))).join(" ");
function safeJSON(v) {
  try {
    return JSON.stringify(v);
  } catch {
    return String(v);
  }
}
for (const level of ["log", "info", "warn", "error", "debug"]) {
  console[level] = (...a) => out({ log: { level, text: fmt(a).slice(0, 4000) } });
}

globalThis.defineTool = (def) => def;

// stdin lines: the job, then replies.
const pending = new Map();
let jobResolve;
const job = new Promise((r) => (jobResolve = r));
let buf = "";
process.stdin.setEncoding("utf8");
process.stdin.on("data", (chunk) => {
  buf += chunk;
  let i;
  while ((i = buf.indexOf("\n")) >= 0) {
    const line = buf.slice(0, i).trim();
    buf = buf.slice(i + 1);
    if (!line) continue;
    let msg;
    try {
      msg = JSON.parse(line);
    } catch {
      continue;
    }
    if (msg.reply !== undefined) {
      const p = pending.get(msg.reply);
      if (p) {
        pending.delete(msg.reply);
        msg.ok ? p.resolve(msg.result) : p.reject(new Error(msg.error || "failed"));
      }
    } else if (jobResolve) {
      jobResolve(msg);
      jobResolve = null;
    }
  }
});

let nextId = 1;
function untilOf(v) {
  if (v === undefined || v === null || v === "") return undefined;
  const d = v instanceof Date ? v : new Date(v);
  if (isNaN(d.getTime())) throw new Error("until must be a date");
  return d.toISOString();
}

function request(op, payload) {
  const id = nextId++;
  return new Promise((resolve, reject) => {
    pending.set(id, { resolve, reject });
    out({ request: { id, op, ...payload } });
  });
}

const TYPES = new Set(["string", "number", "integer", "boolean", "object", "array"]);

function toSchema(params) {
  const properties = {};
  const required = [];
  for (const [key, p] of Object.entries(params || {})) {
    const spec = typeof p === "string" ? { type: p } : { ...p };
    if (!TYPES.has(spec.type)) throw new Error(`param "${key}": type must be one of ${[...TYPES].join(", ")}`);
    const { optional, ...schema } = spec;
    properties[key] = schema;
    if (!optional) required.push(key);
  }
  return { type: "object", properties, required };
}

function coerce(args, schema) {
  const outArgs = { ...(args || {}) };
  for (const key of schema.required) {
    if (outArgs[key] === undefined || outArgs[key] === null || outArgs[key] === "") throw new Error(`missing "${key}"`);
  }
  for (const [key, s] of Object.entries(schema.properties)) {
    const v = outArgs[key];
    if (v === undefined) continue;
    if ((s.type === "number" || s.type === "integer") && typeof v === "string" && v.trim() !== "" && !isNaN(Number(v))) outArgs[key] = Number(v);
    if (s.type === "boolean" && typeof v === "string") outArgs[key] = v === "true";
  }
  return outArgs;
}

async function load(file) {
  const mod = await import(pathToFileURL(file).href);
  const def = mod.default;
  if (!def || typeof def !== "object") throw new Error("the file must `export default defineTool({ ... })`");
  if (typeof def.run !== "function") throw new Error("defineTool needs a run(args, ctx) function");
  if (!def.description || typeof def.description !== "string") throw new Error("defineTool needs a description");
  return def;
}

async function main() {
  const j = await job;
  try {
    const def = await load(j.file);
    const schema = toSchema(def.params);
    if (j.mode === "describe") {
      out({
        done: true,
        result: {
          description: def.description,
          parameters: schema,
          confirm: !!def.confirm,
          confirm_text: typeof def.confirm === "string" ? def.confirm.slice(0, 300) : "",
          timeout: Number(def.timeout) || 0,
          heavy: !!def.heavy,
          webhook: !!def.webhook,
          screen: !!def.screen,
          agent: def.agent !== false,
        },
      });
      return exit();
    }
    const c = j.ctx || {};
    const ctx = {
      app: c.app || "",
      user: Object.freeze({ ...(c.profile || {}), id: c.user || "" }),
      session: c.session || "",
      secrets: Object.freeze({ ...(c.secrets || {}) }),
      db: {
        query: (sql, params = []) => request("db", { sql: String(sql), params }),
      },
      auth: {
        setClaims: (user, claims) => request("claims", { user: String(user), claims: claims || {} }),
      },
      plans: {
        get: (user) => request("plan", { user: String(user), plan_op: "get" }),
        set: (user, plan, opts = {}) =>
          request("plan", { user: String(user), plan_op: "set", plan: String(plan ?? ""), until: untilOf(opts.until) }),
      },
      files: new Proxy({}, { get: () => () => Promise.reject(new Error("ctx.files is not available in this runtime")) }),
      log: (...a) => console.log(...a),
    };
    const result = await def.run(coerce(j.args, schema), ctx);
    out({ done: true, result: result === undefined ? null : result });
  } catch (e) {
    out({ done: true, error: e && e.message ? e.message : String(e) });
  }
  exit();
}

main();
