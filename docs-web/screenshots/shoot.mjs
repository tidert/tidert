import fs from "node:fs";
import path from "node:path";
import { lit, openDashboard, parseArgs, showcaseFill, sleep, themesOf } from "./browser.mjs";
import { shots as all } from "./shots.mjs";

const args = parseArgs();
if (!args.signin) throw new Error("pass --signin=<the sign-in link demo.mjs printed>");
const OUT = path.resolve(args.out || new URL("../public/img/gateway", import.meta.url).pathname);
fs.mkdirSync(OUT, { recursive: true });
const fill = showcaseFill(args.showcase);
const shots = all.map((s) => ({ ...s, path: fill(s.path) }));
const ONLY = args.only ? new Set(args.only.split(",")) : null;
const THEMES = themesOf(args.themes);
const W = Number(args.width || 1440), H = Number(args.height || 900), SCALE = Number(args.scale || 1.5);

const { send, run, settle, viewport, helpers, setTheme, close } = await openDashboard({ signin: args.signin, width: W, height: H, scale: SCALE, chrome: args.chrome });

const made = [];
const failed = [];
for (const theme of THEMES) {
  await setTheme(theme);
  for (const shot of shots) {
    if (ONLY && !ONLY.has(shot.name)) continue;
    try {
      if (shot.height) await viewport(shot.height);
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
    } catch (e) {
      failed.push(`${theme} ${shot.name}: ${e.message.split("\n")[0]}`);
      console.log(`${theme.padEnd(5)} ${shot.name} FAILED ${e.message.split("\n")[0]}`);
    }
    if (shot.height) await viewport();
    await run(`document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));`);
    await sleep(300);
  }
}
await close();
console.log(`${made.length} images in ${OUT}`);
if (failed.length) { console.log(`${failed.length} failed:\n${failed.join("\n")}`); process.exitCode = 1; }
