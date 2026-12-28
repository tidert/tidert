import { spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

export const parseArgs = () => Object.fromEntries(process.argv.slice(2).map((a) => a.replace(/^--/, "").split(/=(.*)/s).slice(0, 2)));

export const lit = (v) => JSON.stringify(v).replace(/[<>/\u2028\u2029]/g, (c) => `\\u${c.charCodeAt(0).toString(16).padStart(4, "0")}`);

export function themesOf(value) {
  const themes = (value || "light,dark").split(",");
  for (const t of themes) if (t !== "light" && t !== "dark") throw new Error(`unknown theme ${t}: use light, dark or both`);
  return themes;
}

export function showcaseFill(file) {
  const showcase = file ? JSON.parse(fs.readFileSync(file, "utf8")) : {};
  return (s) => s.replace(/\{(\w+)\}/g, (_, k) => encodeURIComponent(showcase[k] ?? ""));
}

export async function openDashboard({ signin, width, height, scale, chrome: binary = "google-chrome" }) {
  const base = new URL(signin).origin + "/dashboard";
  const port = 9400 + Math.floor(Math.random() * 400);
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), "tidert-shots-"));
  const chrome = spawn(binary, ["--headless=new", "--lang=en-US", `--remote-debugging-port=${port}`, `--user-data-dir=${profile}`, "--no-first-run", "--hide-scrollbars", "--force-color-profile=srgb", `--window-size=${width},${height}`, "about:blank"], { stdio: "ignore" });
  process.on("exit", () => chrome.kill());

  let ws;
  for (let i = 0; i < 60 && !ws; i++) {
    try {
      const page = (await (await fetch(`http://127.0.0.1:${port}/json`)).json()).find((x) => x.type === "page");
      if (page) ws = new WebSocket(page.webSocketDebuggerUrl);
    } catch {}
    if (!ws) await sleep(250);
  }
  if (!ws) throw new Error(`${binary} did not open a page`);
  await new Promise((r) => (ws.onopen = r));
  let seq = 0;
  const pending = new Map();
  const listeners = new Map();
  ws.onmessage = (m) => {
    const d = JSON.parse(m.data);
    if (d.id && pending.has(d.id)) { pending.get(d.id)(d); pending.delete(d.id); }
    if (d.method) for (const l of listeners.get(d.method) ?? []) l(d.params);
  };
  const send = (method, params = {}) => new Promise((resolve, reject) => {
    const id = ++seq;
    pending.set(id, (d) => (d.error ? reject(new Error(`${method}: ${d.error.message}`)) : resolve(d.result)));
    ws.send(JSON.stringify({ id, method, params }));
  });
  const on = (method, fn) => listeners.set(method, [...(listeners.get(method) ?? []), fn]);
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
  const viewport = (h = height) => send("Emulation.setDeviceMetricsOverride", { width, height: h, deviceScaleFactor: scale, mobile: false });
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
  const setTheme = async (theme) => {
    await run(`localStorage.setItem("dashboard_theme", ${lit(theme)}); document.documentElement.classList.toggle("dark", ${theme === "dark"});`);
    await send("Page.reload");
    await sleep(4000);
  };
  const close = async () => {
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
  };

  await viewport();
  await send("Emulation.setLocaleOverride", { locale: "en-US" });
  await send("Emulation.setTimezoneOverride", { timezoneId: "UTC" });
  await send("Page.enable");
  await send("Page.navigate", { url: signin });
  await sleep(5000);
  return { base, send, on, run, settle, viewport, helpers, setTheme, close };
}
