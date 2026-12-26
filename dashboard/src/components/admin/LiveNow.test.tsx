import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { LiveNow, LiveStatus } from "./LiveNow";

const iso = (secondsAgo: number) => new Date(Date.now() - secondsAgo * 1000).toISOString();
const polled: boolean[] = [];
const state = { live: {} as Record<string, unknown> };

vi.mock("@/lib/api/live", () => ({ useLiveDispatch: () => state.live }));
vi.mock("@/lib/api/auth", () => ({ useUserDirectory: () => ({ data: new Map([["u1", { id: "u1", email: "ada@example.com" }]]) }) }));
vi.mock("@/lib/api/config", () => ({ useCredentials: () => ({ data: { rows: [] } }) }));
vi.mock("@/lib/api/usage", () => ({
  useUsageLive: (_w: number, enabled = true) => {
    polled.push(enabled);
    return enabled ? { data: { requests: 99, cost_usd: 0, errors: 0, p50_latency_ms: null, p95_latency_ms: null, last_event_at: null }, dataUpdatedAt: Date.now() } : { data: undefined, dataUpdatedAt: 0 };
  },
  useLiveSessions: (_w: number, _l: number, enabled = true) => {
    polled.push(enabled);
    return enabled ? { isLoading: false, data: { total: 1, sessions: [{ session_id: "polled", user_id: "u1", app_id: "a", model: "m", calls: 1, agents: 1, tokens: 1, cost_usd: 0, errors: 0, first_call_at: iso(10), last_call_at: iso(10) }] } } : { isLoading: false, data: undefined };
  },
}));

const view = {
  instances: 2,
  stats: { window_seconds: 60, requests: 12, rps: 0.2, errors: 1, tokens_total: 900, cost_usd: 0.5, cache_hits: 0, failover_requests: 0, avg_latency_ms: 900, p50_latency_ms: 1200, p95_latency_ms: 4000, p99_latency_ms: 5000, last_event_at: iso(1), running_calls: 3 },
  working: {
    window_seconds: 300,
    total: 2,
    exact: true,
    sessions: [
      { session_id: "new", user_id: "u1", app_id: "support", model: "claude", calls: 0, agents: 1, tokens: 0, cost_usd: 0, errors: 0, first_call_at: "", last_call_at: "", running: 1, running_since: iso(40) },
      { session_id: "old", user_id: "acme:fred", app_id: "billing", model: "gpt", calls: 7, agents: 3, tokens: 9000, cost_usd: 0.21, errors: 2, first_call_at: iso(200), last_call_at: iso(20), running: 0 },
    ],
  },
};

beforeEach(() => {
  polled.length = 0;
});

describe("Live view", () => {
  it("reads everything from the stream, shows a conversation whose call is still running, and polls nothing", () => {
    state.live = { connected: true, error: null, receivedAt: Date.now(), data: { instance: "i", observed_at: "", inflight: 0, blocked_count: 0, credentials: 0, rows: [], view } };
    render(<MemoryRouter><LiveStatus /><LiveNow /></MemoryRouter>);
    expect(screen.getByText("Live")).toBeInTheDocument();
    expect(screen.getByText(/2 instances/)).toBeInTheDocument();
    expect(screen.getByText("Running now").parentElement).toHaveTextContent("3");
    expect(screen.getByText("Calls / min").parentElement).toHaveTextContent("12");
    const rows = within(screen.getByRole("list", { name: "Working now" })).getAllByRole("listitem");
    expect(rows[0]).toHaveTextContent("ada@example.com");
    expect(rows[0]).toHaveTextContent("1 running");
    expect(rows[0]).toHaveTextContent(/running 4\d s/);
    expect(rows[0]).toHaveAttribute("data-running", "true");
    expect(rows[1]).toHaveTextContent("acme:fred");
    expect(rows[1]).toHaveTextContent("7 calls");
    expect(rows[1]).toHaveTextContent("2 errors");
    expect(polled.every((on) => on === false)).toBe(true);
  });

  it("falls back to reading every few seconds on a gateway that does not push the view, and says so", () => {
    state.live = { connected: true, error: null, receivedAt: Date.now(), data: { instance: "i", observed_at: "", inflight: 0, blocked_count: 0, credentials: 0, rows: [] } };
    render(<MemoryRouter><LiveStatus /><LiveNow /></MemoryRouter>);
    expect(screen.getByText("Every 5 s")).toBeInTheDocument();
    expect(screen.queryByText("Live")).toBeNull();
    expect(screen.getByText("Calls / min").parentElement).toHaveTextContent("99");
    expect(within(screen.getByRole("list", { name: "Working now" })).getAllByRole("listitem")).toHaveLength(1);
    expect(polled.some((on) => on)).toBe(true);
  });

  it("counts a conversation total it could not list in full as approximate", () => {
    state.live = { connected: true, error: null, receivedAt: Date.now(), data: { instance: "i", observed_at: "", inflight: 0, blocked_count: 0, credentials: 0, rows: [], view: { ...view, working: { ...view.working, total: 9000, exact: false } } } };
    render(<MemoryRouter><LiveNow /></MemoryRouter>);
    expect(screen.getByText("Conversations").parentElement).toHaveTextContent("about 9000");
  });
});

describe("Live view on the overview", () => {
  it("takes one line when nobody is working, and five rows with a link to the rest otherwise", () => {
    const quiet = { ...view, stats: { ...view.stats, running_calls: 0 }, working: { window_seconds: 300, total: 0, exact: true, sessions: [] } };
    state.live = { connected: true, error: null, receivedAt: Date.now(), data: { instance: "i", observed_at: "", inflight: 0, blocked_count: 0, credentials: 0, rows: [], view: quiet } };
    const { unmount } = render(<MemoryRouter><LiveNow /></MemoryRouter>);
    expect(screen.getByText(/Nobody is working right now\. Last call 1 s ago\./)).toBeInTheDocument();
    expect(screen.queryByText("Working now")).toBeNull();
    expect(screen.getByText("calls in progress")).toBeInTheDocument();
    unmount();
    const many = Array.from({ length: 8 }, (_, i) => ({ ...view.working.sessions[1], session_id: `c${i}` }));
    state.live = { connected: true, error: null, receivedAt: Date.now(), data: { instance: "i", observed_at: "", inflight: 0, blocked_count: 0, credentials: 0, rows: [], view: { ...view, working: { window_seconds: 300, total: 8, exact: true, sessions: many } } } };
    render(<MemoryRouter><LiveNow /></MemoryRouter>);
    expect(within(screen.getByRole("list", { name: "Working now" })).getAllByRole("listitem")).toHaveLength(5);
    expect(screen.getByRole("link", { name: "See all 8" })).toHaveAttribute("href", "/sessions");
  });
});
