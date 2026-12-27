import { describe, it, expect, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import Overview from "./Overview";

globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;

const requestPages: (string | undefined)[] = [];

const empty = { data: undefined, isLoading: false, error: null };
const today = new Date().toISOString().slice(0, 10);
const daysAgo = (n: number) => {
  const d = new Date();
  d.setUTCDate(d.getUTCDate() - n);
  return d.toISOString().slice(0, 10);
};

vi.mock("recharts", async () => {
  const actual = await vi.importActual<typeof import("recharts")>("recharts");
  return { ...actual, ResponsiveContainer: ({ children }: { children: React.ReactNode }) => <div style={{ width: 800, height: 300 }}>{children}</div> };
});
vi.mock("@/lib/api/auth", () => ({ useUserDirectory: () => ({ data: new Map([["acme:fred", { id: "acme:fred", email: "fred@agency.test", display_name: null }]]) }) }));
vi.mock("@/lib/api/health", () => ({ useHealthz: () => empty, useReadyz: () => empty }));
vi.mock("@/lib/api/costcap", () => ({
  useCostCap: () => empty,
  useUpdateCostCap: () => ({ mutate: vi.fn(), isPending: false }),
  useDisableCostCap: () => ({ mutate: vi.fn(), isPending: false }),
}));
vi.mock("@/lib/api/live", () => ({
  useLiveDispatch: () => ({
    connected: true,
    error: null,
    data: { instance: "i1", observed_at: "", inflight: 2, blocked_count: 1, credentials: 1, rows: [{ cred_id: "cred-1", inflight: 2, total_dispatched: 40, consecutive_429s: 3, blocked: true, blocked_for_s: 12 }] },
  }),
}));
vi.mock("@/lib/api/config", () => ({ useCredentials: () => ({ data: { rows: [{ id: "cred-1", provider_slug: "anthropic", label: "main" }] } }) }));
vi.mock("@/lib/api/usage", () => ({
  useUsageLive: () => ({ data: { requests: 12, cost_usd: 0.5, errors: 0, p50_latency_ms: 1200, p95_latency_ms: 4000, last_event_at: new Date().toISOString() }, dataUpdatedAt: Date.now() }),
  useLiveSessions: () => ({
    data: { total: 1, sessions: [{ session_id: "conv-42", user_id: "acme:fred", app_id: "support-assistant", model: "claude", calls: 7, agents: 3, tokens: 9000, cost_usd: 0.21, errors: 0, first_call_at: new Date().toISOString(), last_call_at: new Date().toISOString() }] },
  }),
  useUsageAnomalies: () => empty,
  useUsageSummary: (span: unknown) =>
    span && typeof span === "object" && "from" in span
      ? { data: { active_users: 2, totals: { requests: 32, tokens_total: 9000, cost_usd: 20, billed_usd: 20, cache_hit_rate: 0.5, cache_read_tokens: 40000 } } }
      : { data: { active_users: 1, totals: { requests: 40, tokens_total: 12000, tokens_input: 10000, tokens_output: 2000, estimated_requests: 2, cost_usd: 30, billed_usd: 30, cache_hit_rate: 0.9, cache_read_tokens: 9000 } } },
  useUsageTimeline: (metric: string) => ({
    data: { series: metric === "cost_usd" ? [{ date: today, value: 30 }, { date: daysAgo(31), value: 20 }] : [{ date: today, value: 40 }] },
  }),
  useUsageTopUsers: () => ({ data: { users: [{ user_id: "acme:fred", value: 30 }] } }),
  useUsageSessionsList: () => ({
    data: { sessions: [{ session_id: "cfd50750-aaaa", user_id: "acme:fred", app_id: "support-assistant", last_seen_at: new Date().toISOString(), events: 4, prompt_tokens: 100000, completion_tokens: 900, cost_usd: 0.32 }] },
  }),
  useUsageByApp: () => ({ data: { apps: [{ app_id: "support-assistant", cost_usd: 30, requests: 40, users: 1, sessions: 3 }] } }),
  useUsageRequestsAdmin: (opts: { cursor?: string }) => {
    requestPages.push(opts.cursor);
    return {
    isFetching: false,
    data: {
      has_more: !opts.cursor,
      next_cursor: opts.cursor ? undefined : "page-2",
      summary: { requests: 40, prompt_tokens: 100000, cache_read_tokens: 90000, completion_tokens: 2000, cost_usd: 30, distinct_users: 1, errors: 2, avg_latency_ms: 1500 },
      items: [{ id: "1", created_at: new Date().toISOString(), user_id: "acme:fred", app_id: "support-assistant", session_id: "cfd50750-aaaa", prompt_tokens: 49760, cache_read_tokens: 49580, completion_tokens: 300, cost_usd: 0.0075 }],
    },
    };
  },
}));

const traced = { tools: [{ name: "crm.lookup", calls: 9, errors: 3, cost_usd: 0, avg_ms: 0, p50_ms: 0, p95_ms: 0, max_ms: 0, top_errors: [] }, { name: "web.search", calls: 3, errors: 0, cost_usd: 0, avg_ms: 0, p50_ms: 0, p95_ms: 0, max_ms: 0, top_errors: [] }] };
vi.mock("@/lib/api/traces", () => ({
  useTraceStats: () => ({ data: { hours: 720, models: [], spans: 12, complete: true, tools: traced.tools } }),
  useTraceFailures: () => ({
    data: {
      causes: [
        { kind: "tool", step: "crm.lookup", code: "timeout", message: "upstream timed out", count: 7, traces: 5, sessions: 3, users: 2, first_ns: 0, last_ns: 0, per_day: {}, recent_traces: [], status: "open" },
        { kind: "model", step: "claude", code: "overloaded", message: "", count: 2, traces: 2, sessions: 1, users: 1, first_ns: 0, last_ns: 0, per_day: {}, recent_traces: [], status: "resolved" },
      ],
    },
  }),
}));

describe("overview", () => {
  const show = () =>
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter>
          <Overview />
        </MemoryRouter>
      </QueryClientProvider>,
    );

  it("shows what the period cost, compared with the previous one, who spent it and on which application", () => {
    show();
    const card = (label: string) => screen.getByRole("group", { name: label });
    const spend = card("Spend");
    expect(spend).toHaveTextContent("$30.00");
    expect(spend).toHaveTextContent("+50%");
    expect(spend.querySelector("[title]")?.getAttribute("title")).toContain("the 30 days before");
    expect(card("From cache")).toHaveTextContent("90%");
    expect(card("From cache")).toHaveTextContent("+40 pts");
    expect(card("Active users")).toHaveTextContent("−50%");
    expect(card("Tokens")).toHaveTextContent("12k");
    expect(card("Tokens")).toHaveTextContent("2.0k output");
    expect(card("Tokens")).not.toHaveTextContent("from cache");
    expect(card("Tokens").getAttribute("title")).toBe("10k in (9.0k from cache) · 2.0k out · includes 2 requests not measured: the provider sent no usage and the model has no public tokenizer");
    expect(screen.getByText("Spend per day")).toBeTruthy();
    expect(screen.getByText("Top users by spend")).toBeTruthy();
    expect(within(screen.getByRole("region", { name: "Spend by application" })).getByRole("link", { name: /support-assistant/ }).getAttribute("href")).toBe("/apps/support-assistant");
    expect(screen.queryByText(/undefined|NaN/)).toBeNull();
  });

  it("fits one screen: no list of requests or conversations to page through", () => {
    show();
    expect(screen.queryByRole("tab", { name: /Requests/ })).toBeNull();
    expect(screen.queryByRole("tab", { name: /Conversations/ })).toBeNull();
    expect(screen.queryByText("Next →")).toBeNull();
    expect(requestPages.every((c) => c === undefined)).toBe(true);
  });

  it("lists what needs attention: a blocked key first, then the open failures, never the resolved ones", () => {
    show();
    const panel = screen.getByRole("region", { name: "Needs attention" });
    const items = within(panel).getAllByRole("listitem").map((li) => li.textContent);
    expect(items[0]).toContain("1 provider key is blocked");
    expect(items[1]).toContain("crm.lookup failed 7 times");
    expect(items[1]).toContain("timeout");
    expect(items.join(" ")).not.toContain("claude");
    expect(within(panel).getAllByRole("link", { name: /crm.lookup/ })[0].getAttribute("href")).toBe("/traces?view=failures");
  });

  it("opens the health sheet from the attention card, naming the blocked key", () => {
    show();
    const panel = screen.getByRole("region", { name: "Needs attention" });
    fireEvent.click(within(panel).getByRole("button", { name: /provider key is blocked/ }));
    const sheet = screen.getByRole("dialog");
    expect(within(sheet).getByText("anthropic · main")).toBeTruthy();
    expect(within(sheet).getByText("blocked 12 s")).toBeTruthy();
    expect(within(sheet).getByText("3 rate limits in a row")).toBeTruthy();
  });

  it("keeps the spend cap and the anomalies one click away", () => {
    show();
    const panel = screen.getByRole("region", { name: "Needs attention" });
    fireEvent.click(within(panel).getByRole("button", { name: /Spend cap/ }));
    expect(within(screen.getByRole("dialog")).getByText(/A ceiling on what the whole gateway spends/)).toBeTruthy();
  });

  it("shows who is working right now, each conversation opening its session", () => {
    show();
    const live = screen.getByRole("region", { name: "Live" });
    expect(within(live).getByRole("group", { name: "running" })).toHaveTextContent("2");
    const row = within(live).getByRole("link", { name: /fred@agency.test/ });
    expect(row.getAttribute("href")).toBe("/sessions/conv-42");
    expect(within(row).getByText("$0.2100")).toBeTruthy();
  });

  it("puts eight figures on one line, the failed calls, the latency and the tool calls among them", () => {
    show();
    const card = (label: string) => screen.getByRole("group", { name: label });
    expect(["Spend", "Requests", "Failed calls", "Avg latency", "Tokens", "From cache", "Active users", "Tool calls"].every((l) => card(l))).toBe(true);
    expect(card("Failed calls")).toHaveTextContent("2");
    expect(card("Failed calls")).toHaveTextContent("5.0% of calls");
    expect(card("Avg latency")).toHaveTextContent("1.5 s");
    expect(card("Tool calls")).toHaveTextContent("12");
    expect(card("Tool calls")).toHaveTextContent("3 failed (25.0%)");
  });

  it("never shows 0 tool calls when no app sends traces: it says how they would come", () => {
    const saved = traced.tools;
    traced.tools = [];
    show();
    const tools = screen.getByRole("group", { name: "Tool calls" });
    expect(tools).toHaveTextContent("—");
    expect(tools).toHaveTextContent(/no traces yet/);
    traced.tools = saved;
  });
});
