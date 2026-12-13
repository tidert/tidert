import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import SessionDetail from "./SessionDetail";
import { fireEvent } from "@testing-library/react";
import type { SessionAnalysis, UsageEvent } from "@/lib/api/usage";

const T1 = "a".repeat(32), T2 = "b".repeat(32);
const event = (id: string, role: string, ts: string, input: number, cost: number): UsageEvent => ({
  id, ts, user_id: "u1", app_id: "support", agent_id: "assistant", run_id: null, session_id: "s1", provider: "anthropic", model: "anthropic/claude-sonnet-5.5",
  served_by: "anthropic", kind: "chat", prompt_tokens: input, completion_tokens: 400, cost_usd: cost, latency_ms: 1200, error_class: null, attempts: 1,
  failover_trail: null, truncated_dropped: 0, cache_hit: false, cache_read_tokens: input * 0.8, cache_write_tokens: 0, agent_role: role, trace_id: role === "worker" ? T1 : null,
});
const analysis: SessionAnalysis = {
  cost_usd: 4.48, window_tokens: 256000, peak_prompt_tokens: 155301,
  by_role: [
    { role: "worker", background: false, calls: 56, cost_usd: 2.56, prompt_tokens: 3829027, cache_read_tokens: 3097813, cache_write_tokens: 573024, completion_tokens: 25917 },
    { role: "compaction", background: true, calls: 16, cost_usd: 1.92, prompt_tokens: 438990, cache_read_tokens: 14040, cache_write_tokens: 936, completion_tokens: 89533 },
  ],
  turns: [
    { trace_id: T1, start: "2026-12-12T15:13:43Z", end: "2026-12-12T15:14:03Z", calls: 2, background_calls: 1, cost_usd: 0.07, background_cost_usd: 0.01, peak_prompt_tokens: 43500 },
    { trace_id: T2, start: "2026-12-12T15:15:34Z", end: "2026-12-12T15:16:16Z", calls: 8, background_calls: 1, cost_usd: 0.9, background_cost_usd: 0.08, peak_prompt_tokens: 155301 },
  ],
  signals: [
    { kind: "background_cost", severity: "high", values: { cost_usd: 1.92, share: 0.43, calls: 16, turns: 14, peak_prompt_tokens: 155301, window_tokens: 256000, peak_share: 0.61 } },
    { kind: "background_cache_low", severity: "high", values: { cache_ratio: 0.03, prompt_tokens: 438990 } },
    { kind: "heaviest_turn", severity: "info", values: { index: 2, trace_id: T2, cost_usd: 0.98, calls: 8, peak_prompt_tokens: 155301 } },
    { kind: "cache_working", severity: "good", values: { cache_ratio: 0.81, calls: 56 } },
  ],
};
const data = {
  session_id: "s1",
  events: [event("1", "worker", "2026-12-12T15:13:50Z", 43500, 0.07), event("2", "compaction", "2026-12-12T15:14:05Z", 7600, 0.01), event("3", "worker", "2026-12-12T15:16:10Z", 155301, 0.2)],
  summary: { total_requests: 3, total_tokens: 1, total_cost_usd: 4.48 },
  truncated: false,
  analysis,
};
vi.mock("@/lib/api/traces", async (orig) => ({
  ...(await orig<typeof import("@/lib/api/traces")>()),
  useTrace: (id: string) => ({
    isLoading: false,
    data: {
      trace_id: id,
      truncated: false,
      spans: [
        { trace_id: id, span_id: "turn" + id.slice(0, 4), service: "tide", name: "agent turn", start_ns: 0, end_ns: 9e9, status_code: 0, is_error: false, cost_usd: 0, attributes: { "tide.agent_id": "assistant", "tide.turn_id": "t" } },
        { trace_id: id, span_id: "aaaaaaaaaaaaaaa1", parent_span_id: "turn" + id.slice(0, 4), service: "gateway", name: "chat m", start_ns: 1e9, end_ns: 2e9, status_code: 0, is_error: false, cost_usd: 0.01, attributes: { "gen_ai.request.model": "m" } },
      ],
    },
  }),
  useCallContent: () => ({ isLoading: false, error: null, data: { input: JSON.stringify({ messages: [{ role: "user", content: "Confirm the Lyon date" }] }), output: JSON.stringify([{ message: { role: "assistant", content: "Done, the draft is ready." } }]), input_bytes: 1, output_bytes: 1, truncated: false } }),
}));
vi.mock("@/lib/api/usage", async (orig) => ({ ...(await orig<typeof import("@/lib/api/usage")>()), useUsageSession: () => ({ isLoading: false, error: null, data }) }));

beforeEach(() => {
  globalThis.ResizeObserver = class { observe() {} disconnect() {} unobserve() {} } as unknown as typeof ResizeObserver;
});

describe("Session detail", () => {
  it("explains where the money went, what it would cost without the unused summaries, and links each message to its trace", () => {
    render(
      <MemoryRouter initialEntries={["/sessions/s1"]}>
        <Routes><Route path="/sessions/:sessionId" element={<SessionDetail />} /></Routes>
      </MemoryRouter>,
    );
    expect(screen.getByText("Why this session cost $4.48")).toBeInTheDocument();
    expect(screen.getAllByText("43%").length).toBeGreaterThan(0);
    expect(screen.getByText(/Background calls cost \$1.92, 43% of the session/)).toBeInTheDocument();
    expect(screen.getByText(/barely use the cache \(3%\)/)).toBeInTheDocument();
    expect(screen.getAllByText("$2.56")).toHaveLength(2);
    expect(screen.getByText(/If summaries were prepared only when needed/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /open its trace/ })).toHaveAttribute("href", `/traces/${T2}`);
    expect(screen.getByRole("link", { name: /Message 1/ })).toHaveAttribute("href", `/traces/${T1}`);
    expect(screen.getByRole("img", { name: /Tokens sent on each model call/ })).toBeInTheDocument();
  });

  it("shows the conversation itself, what the user wrote and what the agent answered", () => {
    render(
      <MemoryRouter initialEntries={["/sessions/s1"]}>
        <Routes><Route path="/sessions/:sessionId" element={<SessionDetail />} /></Routes>
      </MemoryRouter>,
    );
    fireEvent.click(screen.getByText("Show the conversation"));
    expect(screen.getAllByText("Confirm the Lyon date").length).toBe(2);
    expect(screen.getAllByText("Done, the draft is ready.").length).toBe(2);
    expect(screen.getAllByRole("link", { name: "Open its trace" })[0]).toHaveAttribute("href", `/traces/${T1}`);
  });
});

