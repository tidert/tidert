import { describe, it, expect, vi, beforeAll, beforeEach } from "vitest";
import { render, screen, fireEvent } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import Settings, { checkDraft, uptime } from "./Settings";
import type { RuntimeFlag } from "@/lib/api/settings";

const saved: unknown[] = [];
const sent: unknown[] = [];
const ttl: RuntimeFlag = { key: "response_cache_ttl_s", group: "cache", kind: "int", label: "Cache lifetime (s)", description: "How long.", value: 300, editable: true, min: 1, max: 86400 };
const margin: RuntimeFlag = { key: "default_margin_percent", group: "pricing", kind: "float", label: "Default margin (%)", description: "On top.", value: 0, editable: true, min: -100, max: 1000 };
let chatResult: unknown = undefined;

vi.mock("@/lib/api/settings", () => ({
  useRuntimeSettings: () => ({
    isLoading: false, error: null, refetch: () => {},
    data: {
      live_override_enabled: true,
      flags: [margin, { key: "response_cache_enabled", group: "cache", kind: "bool", label: "Response cache", description: "Same call.", value: true, editable: true }, ttl],
      sensitive: [{ key: "database_url", group: "core", label: "Database URL", description: "Where.", configured: true, preview: "postgres://db.internal" }],
    },
  }),
  useUpdateRuntimeSetting: () => ({ isPending: false, mutateAsync: async (b: unknown) => { saved.push(b); return { ok: true }; } }),
}));
vi.mock("@/lib/api/diag", () => ({
  useDiagSystem: () => ({
    error: null, refetch: () => {},
    data: {
      now_utc: new Date().toISOString(), uptime_s: 93784, worker_pid: 42, instance: "gw-1/42", rss_mb: 81.4, cpu_percent: 2.5, database: "postgres", db_ok: true, db_latency_ms: 0.8,
      providers_count: 2, models_count: 5, credentials_count: 0, routes_count: 3, plans_count: 1, revision: "abcdef1234567890", modified: false,
      checks: [{ name: "database", ok: true, detail: "postgres answered in 0.8 ms" }, { name: "keys", ok: false, detail: "0 active provider keys" }],
    },
  }),
  useDiagRefreshCache: () => ({ isPending: false, error: null, mutate: () => {}, data: { ok: false, latency_ms: 4, plans_reloaded: 1, cache: { providers: 2, models: 5 }, failed: { plans: "connection refused" }, instance: "gw-1/42" } }),
  useDiagQuickChat: () => ({ isPending: false, error: null, data: chatResult, mutate: (b: unknown) => sent.push(b) }),
}));
const reopened: number[] = [];
vi.mock("@/lib/api/setup", () => ({
  useReopenSetup: () => ({ isPending: false, mutateAsync: async () => { reopened.push(1); } }),
}));
vi.mock("@/lib/api/config", () => ({
  useModels: () => ({ isLoading: false, data: { rows: [{ alias: "m1", provider_slug: "openai", kind: "chat" }, { alias: "tts", provider_slug: "openai", kind: "audio" }] } }),
  useRoutes: () => ({ data: { rows: [{ id: "r2", model_alias: "m1", priority: 2, provider_slug: "groq", credential_label: "spare" }, { id: "r1", model_alias: "m1", priority: 1, provider_slug: "openai", credential_label: "main" }] } }),
}));

beforeAll(() => {
  globalThis.ResizeObserver = class { observe() {} disconnect() {} unobserve() {} } as unknown as typeof ResizeObserver;
  Element.prototype.scrollIntoView = () => {};
  Element.prototype.hasPointerCapture = () => false;
});
beforeEach(() => { saved.length = 0; sent.length = 0; chatResult = undefined; });

const at = (url: string) => render(<MemoryRouter initialEntries={[url]}><Settings /></MemoryRouter>);

describe("Settings", () => {
  it("refuses a number the gateway would refuse, before sending it", () => {
    expect(checkDraft(ttl, "")).toBe("Enter a number.");
    expect(checkDraft(ttl, "1.5")).toBe("Enter a whole number.");
    expect(checkDraft(ttl, "0")).toBe("At least 1.");
    expect(checkDraft(ttl, "90000")).toBe("At most 86400.");
    expect(checkDraft(margin, "-12.5")).toBe("");
    at("/settings");
    const input = screen.getByLabelText("Cache lifetime (s)");
    fireEvent.change(input, { target: { value: "0" } });
    expect(screen.getByText("At least 1.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    fireEvent.change(input, { target: { value: "600" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(saved).toEqual([{ key: "response_cache_ttl_s", value: 600 }]);
  });

  it("opens the setup again", async () => {
    render(
      <MemoryRouter initialEntries={["/settings"]}>
        <Routes>
          <Route path="/settings" element={<Settings />} />
          <Route path="/setup" element={<div>the setup</div>} />
        </Routes>
      </MemoryRouter>,
    );
    fireEvent.click(screen.getByRole("button", { name: /Run setup again/ }));
    expect(await screen.findByText("the setup")).toBeTruthy();
    expect(reopened).toEqual([1]);
  });

  it("shows a connection without its secret", () => {
    at("/settings");
    expect(screen.getByText("postgres://db.internal")).toBeInTheDocument();
    expect(screen.getByText("Connections")).toBeInTheDocument();
  });

  it("says which check fails and what a reload could not read", () => {
    at("/settings?tab=diagnostics");
    expect(screen.getByRole("tab", { name: "Diagnostics" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("group", { name: "Health" })).toHaveTextContent("1 problem");
    expect(screen.getByRole("group", { name: "Up for" })).toHaveTextContent("1 d 2 h");
    expect(screen.getByText("0 active provider keys")).toBeInTheDocument();
    expect(screen.getByText("Reloaded with errors")).toBeInTheDocument();
    expect(screen.getByText("plans: connection refused")).toBeInTheDocument();
    expect(screen.getByText("Build abcdef123456")).toBeInTheDocument();
  });

  it("tests only chat models and shows a refused call with the provider's status", () => {
    chatResult = { ok: false, model_alias: "m1", provider: "groq", real_model: "llama", credential_label: "spare", latency_ms: 80, upstream_status: 401, error: "bad key" };
    at("/settings?tab=diagnostics");
    expect(screen.getByText("The provider answered HTTP 401")).toBeInTheDocument();
    expect(screen.getByText("bad key")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Send/ })).toBeDisabled();
  });

  it("reads uptime in plain units", () => {
    expect(uptime(42)).toBe("42 s");
    expect(uptime(3720)).toBe("1 h 2 min");
  });
});
