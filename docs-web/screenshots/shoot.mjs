import { spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { shots as all } from "./shots.mjs";

const args = Object.fromEntries(process.argv.slice(2).map((a) => a.replace(/^--/, "").split(/=(.*)/s).slice(0, 2)));
if (!args.signin) throw new Error("pass --signin=<the sign-in link demo.mjs printed>");
const OUT = path.resolve(args.out || new URL("../public/img/gateway", import.meta.url).pathname);
fs.mkdirSync(OUT, { recursive: true });
const showcase = args.showcase ? JSON.parse(fs.readFileSync(args.showcase, "utf8")) : {};
const fill = (s) => s.replace(/\{(\w+)\}/g, (_, k) => encodeURIComponent(showcase[k] ?? ""));
const shots = all.map((s) => ({ ...s, path: fill(s.path) }));
const ONLY = args.only ? new Set(args.only.split(",")) : null;
const THEMES = (args.themes || "light,dark").split(",");
for (const t of THEMES) if (t !== "light" && t !== "dark") throw new Error(`unknown theme ${t}: use light, dark or both`);
const W = Number(args.width || 1440), H = Number(args.height || 900), SCALE = Number(args.scale || 1.5);
const base = new URL(args.signin).origin + "/dashboard";
const port = 9400 + Math.floor(Math.random() * 400);
const profile = fs.mkdtempSync(path.join(os.tmpdir(), "tidert-shots-"));
const browser = args.chrome || "google-chrome";
const chrome = spawn(browser, ["--headless=new", "--lang=en-US", `--remote-debugging-port=${port}`, `--user-data-dir=${profile}`, "--no-first-run", "--hide-scrollbars", "--force-color-profile=srgb", `--window-size=${W},${H}`, "about:blank"], { stdio: "ignore" });
process.on("exit", () => chrome.kill());
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

let ws;
for (let i = 0; i < 60 && !ws; i++) {
  try {
    const page = (await (await fetch(`http://127.0.0.1:${port}/json`)).json()).find((x) => x.type === "page");
    if (page) ws = new WebSocket(page.webSocketDebuggerUrl);
  } catch {}
  if (!ws) await sleep(250);
}
await new Promise((r) => (ws.onopen = r));
let seq = 0;
const pending = new Map();
ws.onmessage = (m) => {
  const d = JSON.parse(m.data);
  if (d.id && pending.has(d.id)) { pending.get(d.id)(d); pending.delete(d.id); }
};
const send = (method, params = {}) => new Promise((resolve, reject) => {
  const id = ++seq;
  pending.set(id, (d) => (d.error ? reject(new Error(`${method}: ${d.error.message}`)) : resolve(d.result)));
  ws.send(JSON.stringify({ id, method, params }));
});
const lit = (v) => JSON.stringify(v).replace(/[<>/\u2028\u2029]/g, (c) => `\\u${c.charCodeAt(0).toString(16).padStart(4, "0")}`);
const run = async (expression) => {
  const r = await send("Runtime.evaluate", { expression: `(async () => { ${expression} })()`, awaitPromise: true, returnByValue: true });
  if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text);
  return r.result.value;
};
const settle = () => run(`
  const quiet = () => !document.querySelector('[aria-busy="true"], .animate-pulse');
  for (let i = 0; i < 40 && !quiet(); i++) await new Promise((r) => setTimeout(r, 250));
  await document.fonts.ready;
`);

await send("Emulation.setDeviceMetricsOverride", { width: W, height: H, deviceScaleFactor: SCALE, mobile: false });
await send("Emulation.setLocaleOverride", { locale: "en-US" });
await send("Emulation.setTimezoneOverride", { timezoneId: "UTC" });
await send("Page.enable");
await send("Page.navigate", { url: args.signin });
await sleep(5000);

const helpers = `
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const byText = (sel, re) => [...document.querySelectorAll(sel)].filter((e) => re.test(e.textContent.trim().replace(/\\s+/g, " "))).pop();
  const click = async (sel, re) => {
    let e;
    for (let i = 0; i < 24 && !(e = byText(sel, re)); i++) await sleep(250);
    if (!e) throw new Error("nothing to click: " + re);
    for (const type of ["pointerdown", "mousedown", "pointerup", "mouseup"]) e.dispatchEvent(new (type.startsWith("pointer") ? PointerEvent : MouseEvent)(type, { bubbles: true, button: 0 }));
    e.click();
    await sleep(900);
  };
  const go = async (to) => { history.pushState({}, "", ${lit(base)} + to); dispatchEvent(new PopStateEvent("popstate")); await sleep(2500); };
`;

const made = [];
const failed = [];
for (const theme of THEMES) {
  await run(`localStorage.setItem("dashboard_theme", ${lit(theme)}); document.documentElement.classList.toggle("dark", ${theme === "dark"});`);
  await send("Page.reload");
  await sleep(4000);
  for (const shot of shots) {
    if (ONLY && !ONLY.has(shot.name)) continue;
    try {
    if (shot.height) await send("Emulation.setDeviceMetricsOverride", { width: W, height: shot.height, deviceScaleFactor: SCALE, mobile: false });
    await run(`${helpers} await go(${lit(shot.path)});`);
    await settle();
    if (shot.act) await run(`${helpers} ${shot.act}`);
    await sleep(shot.wait ?? 1200);
    await settle();
    let clip;
    if (shot.clip) {
      const box = await run(`const e = document.querySelector(${lit(shot.clip)}); if (!e) return null; const r = e.getBoundingClientRect(); return { x: r.x, y: r.y, width: r.width, height: r.height };`);
      if (!box) throw new Error(`${shot.name}: ${shot.clip} is not on the page`);
      const pad = shot.pad ?? 0;
      clip = { x: Math.max(0, box.x - pad), y: Math.max(0, box.y - pad), width: box.width + 2 * pad, height: box.height + 2 * pad, scale: 1 };
    }
    const img = await send("Page.captureScreenshot", { format: "webp", quality: 82, ...(clip ? { clip } : {}) });
    const file = path.join(OUT, `${shot.name}${theme === "dark" ? "-dark" : ""}.webp`);
    fs.writeFileSync(file, Buffer.from(img.data, "base64"));
    made.push(file);
    console.log(`${theme.padEnd(5)} ${shot.name}`);
    if (shot.after) await run(`${helpers} ${shot.after}`);
    } catch (e) {
      failed.push(`${theme} ${shot.name}: ${e.message.split("\n")[0]}`);
      console.log(`${theme.padEnd(5)} ${shot.name} FAILED ${e.message.split("\n")[0]}`);
    }
    if (shot.height) await send("Emulation.setDeviceMetricsOverride", { width: W, height: H, deviceScaleFactor: SCALE, mobile: false });
    await run(`document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));`);
    await sleep(300);
  }
}
await send("Browser.close").catch(() => {});
await new Promise((r) => (chrome.exitCode !== null ? r() : chrome.once("exit", r)));
for (let i = 0; fs.existsSync(profile); i++) {
  try {
    fs.rmSync(profile, { recursive: true, force: true });
  } catch (e) {
    if (i === 20) throw e;
    await sleep(250);
  }
}
console.log(`${made.length} images in ${OUT}`);
if (failed.length) { console.log(`${failed.length} failed:\n${failed.join("\n")}`); process.exitCode = 1; }
