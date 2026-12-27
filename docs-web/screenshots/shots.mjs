const openFirst = (prefix) => `
  const link = [...document.querySelectorAll('a[href*="${prefix}"]')].find((a) => !a.href.endsWith("${prefix}"));
  if (!link) throw new Error("no link to ${prefix}");
  link.click();
  await sleep(3000);
`;
const scrollTo = (re) => `
  const target = byText("h1,h2,h3,h4,p,span,div", ${re});
  if (!target) throw new Error("nothing titled " + ${re});
  target.scrollIntoView({ block: "start" });
  document.querySelector("main")?.scrollBy(0, -16);
  await sleep(1200);
`;
const palette = (query) => `
  window.dispatchEvent(new KeyboardEvent("keydown", { key: "k", ctrlKey: true }));
  await sleep(600);
  const input = document.querySelector('[role="dialog"] input');
  if (!input) throw new Error("the command palette did not open");
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(input, ${JSON.stringify(query).replace(/[<>/\u2028\u2029]/g, (c) => `\\u${c.charCodeAt(0).toString(16).padStart(4, "0")}`)});
  input.dispatchEvent(new Event("input", { bubbles: true }));
  await sleep(800);
`;
const dialog = (button) => ({ act: `await click("button", ${button});`, clip: '[role="dialog"]', pad: 0, wait: 1000 });

export const shots = [
  { name: "overview", path: "/" },
  { name: "traces", path: "/traces" },
  { name: "trace", path: "/traces/{trace}" },
  { name: "trace-context", path: "/traces/{trace}", act: `await click("[role=tab]", /^Context/);` },
  { name: "trace-cost", path: "/traces/{trace}", act: `await click("[role=tab]", /^Cost/);` },
  { name: "traces-tools", path: "/traces?view=tools&period=7d" },
  { name: "traces-failures", path: "/traces?view=failures&period=7d" },
  { name: "sessions", path: "/sessions" },
  { name: "session", path: "/sessions/{session}" },
  { name: "session-2", path: "/sessions/{session}", act: scrollTo("/^Context/i") },
  { name: "usage", path: "/usage" },
  { name: "usage-2", path: "/usage", act: scrollTo("/^Top providers/i") },
  { name: "users", path: "/users" },
  { name: "user", path: "/users/{user}" },
  { name: "apps", path: "/apps" },
  { name: "app", path: "/apps/support-assistant" },
  { name: "datasets", path: "/datasets" },
  { name: "palette", path: "/", act: palette("gpt"), clip: '[role="dialog"]', pad: 24 },
  { name: "providers", path: "/providers" },
  { name: "credentials", path: "/credentials" },
  { name: "categories", path: "/credentials", act: `await click('[role="tab"]', /^Tiers/);` },
  { name: "models", path: "/models" },
  { name: "routing", path: "/routing" },
  { name: "plans", path: "/plans" },
  { name: "api-keys", path: "/api-keys" },
  { name: "alerts", path: "/alerts" },
  { name: "pivot", path: "/pivot" },
  { name: "compare", path: "/compare" },
  { name: "experiments", path: "/experiments" },
  { name: "audit", path: "/audit" },
  { name: "settings", path: "/settings" },
  { name: "diagnostics", path: "/diagnostics" },
  { name: "dialog-provider", path: "/providers", ...dialog("/^New provider$/") },
  { name: "dialog-credential", path: "/credentials?provider=openai", act: `await sleep(1500);`, clip: '[role="dialog"]', pad: 0, wait: 1000 },
  { name: "dialog-model", path: "/models", ...dialog("/^New model$/") },
  { name: "dialog-apikey", path: "/api-keys", ...dialog("/^New key$/"), height: 1300 },
  { name: "dialog-plan", path: "/plans", ...dialog("/^New plan$/") },
  { name: "dialog-route", path: "/routing", ...dialog("/^Add route$/") },
  { name: "dialog-rule", path: "/alerts", ...dialog("/^New rule$|^Add a rule$/") },
];
