import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import AppDetail from "./AppDetail";
import AppsList, { buildAppTagSnippets } from "./AppsList";

globalThis.ResizeObserver ??= class ResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
};

vi.mock("@/components/admin/UserCell", () => ({
  UserCell: ({ user_id }: { user_id: string }) => <span>{user_id}</span>,
}));

vi.mock("@/lib/api/config", async () => {
  const actual = await vi.importActual<typeof import("@/lib/api/config")>("@/lib/api/config");
  return { ...actual, useModels: () => ({ isLoading: false, data: { rows: [{ alias: "house-model" }] } }) };
});

vi.mock("@/lib/api/usage", async () => {
  const actual = await vi.importActual<typeof import("@/lib/api/usage")>("@/lib/api/usage");
  return {
    ...actual,
    useUsageByApp: () => ({
      isLoading: false,
      data: {
        days: 30,
        user_id: null,
        apps: [
          {
            app_id: "support-assistant",
            requests: 50,
            tokens_total: 32000,
            tokens_input: 24000,
            tokens_output: 8000,
            cost_usd: 0.64,
            users: 2,
            agents: 1,
            sessions: 0,
            avg_latency_ms: 920,
            first_seen_at: "2026-12-10T00:00:00Z",
            last_seen_at: "2026-12-27T08:30:00Z",
          },
        ],
      },
    }),
    useUsageAppUsers: () => ({
      isLoading: false,
      data: {
        days: 30,
        app_id: "support-assistant",
        users: [
          {
            user_id: "alice@acme.example",
            requests: 50,
            tokens_total: 32000,
            cost_usd: 0.64,
            sessions: 0,
            last_seen_at: "2026-12-27T08:30:00Z",
          },
        ],
      },
    }),
    useUsageAppAgents: () => ({
      isLoading: false,
      data: {
        days: 30,
        app_id: "support-assistant",
        user_id: null,
        agents: [
          {
            agent_id: "triage-router",
            requests: 50,
            tokens_total: 32000,
            cost_usd: 0.64,
            users: 2,
            sessions: 0,
            avg_latency_ms: 920,
            last_seen_at: "2026-12-27T08:30:00Z",
          },
        ],
      },
    }),
    useUsageConversations: () => ({
      isLoading: false,
      data: {
        days: 30,
        app_id: "support-assistant",
        user_id: null,
        total_sessions: 0,
        single_event_sessions: 0,
        avg_events_per_session: 0,
        median_events_per_session: 0,
        p95_events_per_session: 0,
        max_events_per_session: 0,
      },
    }),
    useUsagePivot: () => ({
      isLoading: false,
      data: {
        row: "model",
        col: "day",
        value: "cost_usd",
        days: 30,
        row_keys: ["anthropic/claude-sonnet-4.5", "deepseek/deepseek-chat"],
        col_keys: ["2026-12-26", "2026-12-27"],
        row_totals: {
          "anthropic/claude-sonnet-4.5": 0.48,
          "deepseek/deepseek-chat": 0.16,
        },
        col_totals: {
          "2026-12-26": 0.24,
          "2026-12-27": 0.4,
        },
        cells: [],
        grand_total: 0.64,
        truncated: false,
        available_dims: ["model", "day"],
        available_values: ["cost_usd"],
      },
    }),
    useUsageRequestsAdmin: () => ({
      isLoading: false,
      isFetching: false,
      data: {
        days: 30,
        has_more: false,
        summary: {
          requests: 50,
          prompt_tokens: 24000,
          completion_tokens: 8000,
          cache_read_tokens: 12000,
          cache_write_tokens: 0,
          cost_usd: 0.64,
          avg_latency_ms: 920,
          errors: 0,
          distinct_users: 2,
          distinct_models: 2,
        },
        items: [
          {
            id: "701",
            user_id: "alice@acme.example",
            created_at: "2026-12-27T08:30:00Z",
            provider: "openrouter",
            model: "anthropic/claude-sonnet-4.5",
            agent_id: "triage-router",
            agent_role: null,
            app_id: "support-assistant",
            session_id: null,
            prompt_tokens: 1000,
            completion_tokens: 300,
            cache_read_tokens: 500,
            cache_write_tokens: 0,
            latency_ms: 1500,
            cost_usd: 0.014,
            served_by: "openrouter",
            error_class: "",
            error_code: "",
            kind: "completion",
            attempts: 1,
          },
        ],
      },
    }),
  };
});

describe("Open-source AppsList and AppDetail", () => {
  it("generates X-App-Id snippets for a model the gateway serves", () => {
    const snippets = buildAppTagSnippets("http://gw.example", "support-assistant", "house-model");
    expect(snippets.curl).toContain('-H "X-App-Id: support-assistant"');
    expect(snippets.curl).toContain('"model": "house-model"');
    expect(snippets.ts).toContain('"X-App-Id": "support-assistant"');
    expect(snippets.py).toContain('model="house-model"');
    expect(snippets.curl).not.toContain("gpt-4o-mini");
  });

  it("renders AppsList KPIs, spend share, and Pivot drilldown", () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={["/apps"]}>
          <AppsList />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(screen.getByText("support-assistant")).toBeTruthy();
    expect(screen.getByText("100%")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Open support-assistant in Pivot" }).getAttribute("href")).toBe("/usage?tab=pivot&app=support-assistant");
  });

  it("renders AppDetail with the provider that served each call, the cache share of input, and no invented status", () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={["/apps/support-assistant"]}>
          <Routes>
            <Route path="/apps/:appId" element={<AppDetail />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe("support-assistant");
    expect(screen.getByText("openrouter")).toBeTruthy();
    expect(screen.queryByText("Anthropic")).toBeNull();
    expect(screen.getAllByText("anthropic/claude-sonnet-4.5").length).toBeGreaterThan(0);
    expect(screen.getByText("50%")).toBeTruthy();
    expect(screen.getByText("OK")).toBeTruthy();
    expect(screen.queryByText("200")).toBeNull();
    expect(screen.queryByText(/tok\/s/)).toBeNull();
    expect(screen.getAllByText("triage-router").length).toBeGreaterThan(0);
    expect(screen.getAllByText("alice@acme.example").length).toBeGreaterThan(0);
    expect(screen.queryByText(/Conversation depth/i)).toBeNull();
  });
});
