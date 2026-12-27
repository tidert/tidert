const nav = (title) => ({ to: ["nav a, [data-sidebar] a", new RegExp(`^${title}`)], click: true });
const tab = (title) => ({ to: ['[role="tab"]', new RegExp(`^${title}`)], click: true });

export const clips = [
  {
    name: "clip-trace",
    path: "/traces/{trace}",
    steps: [
      { wait: 900 },
      { to: ["div, button, span", /^get_order/, 0], click: true },
      { wait: 2200 },
      tab("Context"),
      { wait: 2400 },
      tab("Cost"),
      { wait: 2600 },
    ],
  },
  {
    name: "clip-replay",
    path: "/traces/{trace}",
    steps: [
      { wait: 1000 },
      { to: ['button[aria-label="Replay"]', /^$/], click: true },
      { wait: 9000 },
    ],
  },
  {
    name: "clip-app",
    path: "/apps",
    steps: [
      { wait: 1200 },
      { to: ["a", /^support-assistant$/], click: true },
      { wait: 1800 },
      { to: ["button", /^Requests$/], click: true },
      { wait: 1500 },
      { to: ["button", /^Scope$/, 0], click: true },
      { wait: 2500 },
    ],
  },
  {
    name: "clip-search",
    path: "/",
    steps: [
      { wait: 1200 },
      { key: "k", ctrl: true },
      { wait: 500 },
      { type: "gpt-5" },
      { wait: 900 },
      { key: "Enter" },
      { wait: 2600 },
    ],
  },
  {
    name: "clip-live",
    path: "/",
    focus: ['section[aria-label="Live"]', /./],
    scale: 3,
    steps: [{ wait: 10000 }],
  },
  {
    name: "clip-failures",
    path: "/traces?view=failures&period=7d",
    steps: [
      { wait: 900 },
      { to: ["tr", /create_refund/, 0], click: true },
      { wait: 3200 },
    ],
  },
  {
    name: "clip-compare",
    path: "/compare",
    steps: [
      { wait: 1500 },
      { to: ["tr", /^mistral-small/, 0], ms: 900 },
      { wait: 1500 },
      { scroll: 520, ms: 1600 },
      { wait: 2500 },
    ],
  },
  {
    name: "tour",
    path: "/",
    steps: [
      { wait: 3500 },
      nav("Traces"),
      { wait: 1800 },
      { go: "/traces/{trace}" },
      { wait: 800 },
      { to: ['button[aria-label="Replay"]', /^$/], click: true },
      { wait: 7500 },
      tab("Cost"),
      { wait: 2200 },
      nav("Sessions"),
      { wait: 2000 },
      nav("Usage"),
      { wait: 2200 },
      { scroll: 500, ms: 1500 },
      { wait: 1500 },
      nav("Compare"),
      { wait: 3500 },
    ],
  },
];
