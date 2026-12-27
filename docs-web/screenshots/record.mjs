import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { lit, openDashboard, parseArgs, showcaseFill, sleep, themesOf } from "./browser.mjs";
import { clips as all } from "./clips.mjs";

const args = parseArgs();
if (!args.signin) throw new Error("pass --signin=<the sign-in link demo.mjs printed>");
const OUT = path.resolve(args.out || new URL("../public/video/gateway", import.meta.url).pathname);
fs.mkdirSync(OUT, { recursive: true });
const fill = showcaseFill(args.showcase);
const ONLY = args.only ? new Set(args.only.split(",")) : null;
const THEMES = themesOf(args.themes);
const W = Number(args.width || 1440), H = Number(args.height || 900), SCALE = Number(args.scale || 1.5);
const VIDEO_WIDTH = Number(args["video-width"] || W);

const cursor = `
  if (!document.getElementById("demo-cursor")) {
    const c = document.createElement("div");
    c.id = "demo-cursor";
    c.innerHTML = '<svg width="22" height="22" viewBox="0 0 24 24"><path d="M4 2l15 10-6.5 1.4L16 21l-3 1.3-3.4-7.6L4 19z" fill="#111" stroke="#fff" stroke-width="1.5" stroke-linejoin="round"/></svg>';
    Object.assign(c.style, { position: "fixed", left: "0", top: "0", zIndex: "2147483647", pointerEvents: "none", transform: "translate(-100px,-100px)", transition: "scale .12s" });
    document.documentElement.appendChild(c);
    addEventListener("mousemove", (e) => { c.style.transform = "translate(" + (e.clientX - 3) + "px," + (e.clientY - 2) + "px)"; }, true);
    addEventListener("mousedown", () => { c.style.scale = "0.85"; }, true);
    addEventListener("mouseup", () => { c.style.scale = "1"; }, true);
  }
`;

const { send, on, run, settle, helpers, setTheme, close } = await openDashboard({ signin: args.signin, width: W, height: H, scale: SCALE, chrome: args.chrome });
await send("Page.addScriptToEvaluateOnNewDocument", { source: `addEventListener("DOMContentLoaded", () => { ${cursor} });` });

let frames = [];
on("Page.screencastFrame", (p) => {
  frames.push({ data: p.data, at: p.metadata.timestamp });
  send("Page.screencastFrameAck", { sessionId: p.sessionId }).catch(() => {});
});

let mouse = { x: W / 2, y: H / 2 };
const ease = (t) => (t < 0.5 ? 2 * t * t : 1 - (-2 * t + 2) ** 2 / 2);
async function moveTo(x, y, ms = 700) {
  const from = { ...mouse };
  const steps = Math.max(8, Math.round(ms / 16));
  for (let i = 1; i <= steps; i++) {
    const t = ease(i / steps);
    mouse = { x: from.x + (x - from.x) * t, y: from.y + (y - from.y) * t };
    await send("Input.dispatchMouseEvent", { type: "mouseMoved", x: mouse.x, y: mouse.y });
    await sleep(ms / steps);
  }
}
async function locate([selector, pattern, nth = -1]) {
  const box = await run(`${helpers}
    const re = new RegExp(${lit(pattern.source)}, ${lit(pattern.flags)});
    let found = [];
    for (let i = 0; i < 24 && !found.length; i++) {
      found = [...document.querySelectorAll(${lit(selector)})].filter((e) => e.offsetParent && re.test(e.textContent.trim().replace(/\\s+/g, " ")));
      if (!found.length) await sleep(250);
    }
    const e = found.at(${nth});
    if (!e) return null;
    e.scrollIntoView({ block: "nearest" });
    const r = e.getBoundingClientRect();
    return { x: r.x + Math.min(r.width / 2, 60), y: r.y + r.height / 2 };`);
  if (!box) throw new Error(`nothing matches ${selector} ${pattern}`);
  return box;
}
async function clickHere() {
  await send("Input.dispatchMouseEvent", { type: "mousePressed", x: mouse.x, y: mouse.y, button: "left", clickCount: 1 });
  await sleep(90);
  await send("Input.dispatchMouseEvent", { type: "mouseReleased", x: mouse.x, y: mouse.y, button: "left", clickCount: 1 });
}
const KEYS = { Enter: 13, Escape: 27, ArrowDown: 40, k: 75 };
async function key(name, modifiers = 0) {
  const code = KEYS[name];
  const base = { key: name, windowsVirtualKeyCode: code, nativeVirtualKeyCode: code, modifiers, code: name.length === 1 ? `Key${name.toUpperCase()}` : name };
  await send("Input.dispatchKeyEvent", { type: modifiers ? "rawKeyDown" : "keyDown", ...base, ...(name === "Enter" ? { text: "\r" } : {}) });
  await send("Input.dispatchKeyEvent", { type: "keyUp", ...base });
}

async function play(step) {
  if (step.wait) return sleep(step.wait);
  if (step.go) { await run(`${helpers} await go(${lit(fill(step.go))});`); return settle(); }
  if (step.to) {
    const at = await locate(step.to);
    await moveTo(at.x, at.y, step.ms);
    if (step.click) { await sleep(150); await clickHere(); await sleep(400); await settle(); }
    return;
  }
  if (step.type) {
    for (const ch of step.type) { await send("Input.insertText", { text: ch }); await sleep(110); }
    return;
  }
  if (step.key) return key(step.key, step.ctrl ? 2 : 0);
  if (step.scroll) {
    const n = 30;
    for (let i = 0; i < n; i++) { await send("Input.dispatchMouseEvent", { type: "mouseWheel", x: mouse.x, y: mouse.y, deltaX: 0, deltaY: step.scroll / n }); await sleep((step.ms ?? 1200) / n); }
    return;
  }
  throw new Error(`unknown step ${JSON.stringify(step)}`);
}

async function region([selector, pattern], pad = 10) {
  const box = await run(`
    const re = new RegExp(${lit(pattern.source)}, ${lit(pattern.flags)});
    const found = [...document.querySelectorAll(${lit(selector)})].filter((e) => e.offsetParent && re.test(e.textContent.trim().replace(/\\s+/g, " ")));
    const area = (e) => e.getBoundingClientRect().width * e.getBoundingClientRect().height;
    const e = found.sort((a, b) => area(a) - area(b))[0];
    if (!e) return null;
    const r = e.getBoundingClientRect();
    return { x: r.x, y: r.y, width: r.width, height: r.height };`);
  if (!box) throw new Error(`nothing to focus on: ${selector} ${pattern}`);
  const x = Math.max(0, box.x - pad), y = Math.max(0, box.y - pad);
  return { x, y, width: Math.min(W - x, box.width + 2 * pad), height: Math.min(H - y, box.height + 2 * pad) };
}

function encode(name, list, width = VIDEO_WIDTH) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "tidert-clip-"));
  try {
    const lines = [];
    list.forEach((f, i) => {
      const file = path.join(dir, `${String(i).padStart(5, "0")}.jpg`);
      fs.writeFileSync(file, Buffer.from(f.data, "base64"));
      lines.push(`file '${file}'`, `duration ${Math.max(f.duration, 1 / 60).toFixed(4)}`);
    });
    lines.push(`file '${path.join(dir, `${String(list.length - 1).padStart(5, "0")}.jpg`)}'`);
    fs.writeFileSync(path.join(dir, "frames.txt"), lines.join("\n"));
    const out = path.join(OUT, `${name}.mp4`);
    const r = spawnSync("nice", ["-n", "19", "ffmpeg", "-y", "-loglevel", "error", "-threads", "2", "-f", "concat", "-safe", "0", "-i", path.join(dir, "frames.txt"),
      "-vf", `scale='min(${width},iw)':-2:flags=lanczos,fps=30,format=yuv420p`, "-c:v", "libx264", "-preset", "slow", "-crf", "24", "-movflags", "+faststart", "-an", out], { stdio: "inherit" });
    if (r.status !== 0) throw new Error(`ffmpeg failed on ${name}`);
    return out;
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}

const made = [];
const failed = [];
for (const theme of THEMES) {
  await setTheme(theme);
  await run(cursor);
  for (const clip of all) {
    if (ONLY && !ONLY.has(clip.name)) continue;
    if (clip.themes && !clip.themes.includes(theme)) continue;
    const name = `${clip.name}${theme === "dark" ? "-dark" : ""}`;
    try {
      const scale = clip.scale ?? SCALE;
      await send("Emulation.setDeviceMetricsOverride", { width: W, height: H, deviceScaleFactor: scale, mobile: false });
      await run(`${helpers} await go(${lit(fill(clip.path))});`);
      await settle();
      await run(cursor);
      if (clip.start) await moveTo(clip.start[0], clip.start[1], 1);
      else if (clip.focus) await moveTo(W - 4, H - 4, 1);
      else await moveTo(W * 0.6, H * 0.55, 1);
      const focus = clip.focus ? await region(clip.focus) : null;
      await sleep(600);
      frames = [];
      let grabbing = !!focus;
      const grab = (async () => {
        while (grabbing) {
          const shot = await send("Page.captureScreenshot", { format: "jpeg", quality: 92, clip: { ...focus, scale: 1 } });
          frames.push({ data: shot.data, at: Date.now() / 1000 });
          await sleep(66);
        }
      })();
      if (!focus) await send("Page.startScreencast", { format: "jpeg", quality: 92, everyNthFrame: 1 });
      const started = Date.now() / 1000;
      for (const step of clip.steps) await play(step);
      const stopped = Date.now() / 1000;
      grabbing = false;
      await grab;
      if (!focus) await send("Page.stopScreencast");
      if (!frames.length) throw new Error("no frame recorded");
      const list = frames.map((f, i) => ({ data: f.data, duration: (frames[i + 1]?.at ?? stopped) - Math.max(f.at, i ? f.at : started) }));
      made.push(encode(name, list, focus ? Math.round(focus.width * SCALE) : VIDEO_WIDTH));
      console.log(`${theme.padEnd(5)} ${clip.name} ${(stopped - started).toFixed(1)} s, ${frames.length} frames`);
    } catch (e) {
      await send("Page.stopScreencast").catch(() => {});
      failed.push(`${name}: ${e.message.split("\n")[0]}`);
      console.log(`${theme.padEnd(5)} ${clip.name} FAILED ${e.message.split("\n")[0]}`);
    }
    await send("Emulation.setDeviceMetricsOverride", { width: W, height: H, deviceScaleFactor: SCALE, mobile: false });
    await key("Escape");
    await sleep(300);
  }
}
await close();
console.log(`${made.length} videos in ${OUT}`);
if (failed.length) { console.log(`${failed.length} failed:\n${failed.join("\n")}`); process.exitCode = 1; }
