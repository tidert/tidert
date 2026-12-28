import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import Users from "./Users";
import UserDetail from "./UserDetail";

globalThis.ResizeObserver ??= class ResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
};

const state = vi.hoisted(() => ({
  topSpenders: [] as { user_id: string; value: number }[],
  quota: null as unknown,
}));

const recent = new Date(Date.now() - 60_000).toISOString();
const future = (ms: number) => new Date(Date.now() + ms).toISOString();

vi.mock("@/lib/api/auth", () => ({
  useAdminUsers: () => ({
    isLoading: false,
    data: {
      total: 3,
      has_more: false,
      users: [
        { id: "usr_maya", email: "maya@northwind.example", display_name: "Maya Chen", first_seen_at: "2026-11-29T10:00:00Z", last_seen_at: recent, plan_id: "pro", wallet_usd: 25 },
        { id: "usr_hugo", email: "hugo@northwind.example", display_name: "Hugo Laurent", first_seen_at: "2026-12-01T10:00:00Z", last_seen_at: recent, plan_id: null, wallet_usd: 0 },
        { id: "usr_ines", email: null, display_name: null, first_seen_at: "2026-12-02T10:00:00Z", last_seen_at: recent, plan_id: null, wallet_usd: 0 },
      ],
    },
  }),
  useAdminUser: () => ({
    isLoading: false,
    data: { id: "usr_maya", email: "maya@northwind.example", display_name: "Maya Chen", first_seen_at: "2026-11-29T10:00:00Z", last_seen_at: recent, plan_id: "trial", wallet_usd: 25 },
  }),
}));

vi.mock("@/lib/api/plans", () => ({
  usePlans: () => ({
    data: [
      { id: "starter", name: "Starter", is_default: true },
      { id: "pro", name: "Pro", is_default: false },
      { id: "trial", name: "Trial", is_default: false },
    ],
  }),
}));

vi.mock("@/lib/api/users", () => ({
  useUserQuota: () => ({ isLoading: false, data: state.quota, error: null }),
  useAssignUserPlan: () => ({ mutateAsync: vi.fn(), isPending: false }),
  useResetUserQuota: () => ({ mutateAsync: vi.fn(), isPending: false }),
  useCreditUserWallet: () => ({ mutateAsync: vi.fn(), isPending: false }),
}));

vi.mock("@/lib/api/usage", async () => {
  const actual = await vi.importActual<typeof import("@/lib/api/usage")>("@/lib/api/usage");
  const empty = { isLoading: false, data: undefined, error: null };
  return {
    ...actual,
    useUsageTopUsers: () => ({ isLoading: false, data: { metric: "cost_usd", days: 30, users: state.topSpenders } }),
    useUsageRequestsAdmin: () => ({
      isLoading: false,
      data: { summary: { requests: 355, prompt_tokens: 1_500_000, completion_tokens: 58_000, cache_read_tokens: 0, cache_write_tokens: 0, cost_usd: 0.986, avg_latency_ms: 2000, errors: 4, distinct_users: 1, distinct_models: 6 }, items: [], has_more: false },
    }),
    useUsageConversations: () => empty,
    useUsagePivot: () => empty,
    useUsageForecast: () => ({ isLoading: false, data: { daily_avg_cost_usd: 0.03, days_remaining_in_month: 3, month_to_date_cost_usd: 0.98, projected_eom_cost_usd: 1.07, daily_avg_tokens: 0, daily_avg_requests: 0, days_lookback: 7, user_id: "usr_maya", series: [] } }),
    useUsageUserApps: () => ({ isLoading: false, data: { days: 30, user_id: "usr_maya", apps: [] } }),
  };
});

function renderAt(path: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path="/users" element={<Users />} />
          <Route path="/users/:userId" element={<UserDetail />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const counter = (metric: string, window: string, value: number, end = future(86_400_000)) => ({ metric, window, value, bucket_start: "2026-12-01T00:00:00Z", bucket_end: end });

beforeEach(() => {
  state.topSpenders = [];
  state.quota = null;
});

describe("Users list", () => {
  it("names the plan, and the default plan of a user without one", () => {
    state.topSpenders = [{ user_id: "usr_maya", value: 0.98 }];
    renderAt("/users");
    const maya = screen.getByText("Maya Chen").closest("tr")!;
    expect(within(maya).getByText("Pro")).toBeInTheDocument();
    const hugo = screen.getByText("Hugo Laurent").closest("tr")!;
    expect(within(hugo).getByText("Starter")).toBeInTheDocument();
    expect(within(hugo).getByText("default")).toBeInTheDocument();
  });

  it("shows $0.00 for a user absent from a complete spend ranking", () => {
    state.topSpenders = [{ user_id: "usr_maya", value: 0.98 }];
    renderAt("/users");
    expect(within(screen.getByText("Hugo Laurent").closest("tr")!).getByText("$0.00")).toBeInTheDocument();
    expect(within(screen.getByText("Maya Chen").closest("tr")!).getByText("$0.9800")).toBeInTheDocument();
  });

  it("shows an upper bound when the ranking is cut and the user is not in it", () => {
    state.topSpenders = Array.from({ length: 100 }, (_, i) => ({ user_id: `usr_${i}`, value: 10 - i * 0.05 }));
    renderAt("/users");
    expect(within(screen.getByText("Hugo Laurent").closest("tr")!).getByText("< $5.05")).toBeInTheDocument();
  });

  it("falls back to the id when a user has no name nor email", () => {
    renderAt("/users");
    expect(screen.getAllByText("usr_ines").length).toBeGreaterThan(0);
  });
});

describe("User detail", () => {
  const quota = (over: Record<string, unknown> = {}) => ({
    user_id: "usr_maya",
    plan_id: "trial",
    has_override: false,
    override_quota_def: null,
    extra_usage_def: null,
    effective_limits: { requests: { per_month: { limit: 600 } }, cost_usd: { per_month: { limit: 1.25 } } },
    overage_balance_usd: 25,
    overage_granted_total_usd: 25,
    usage: {
      user_id: "usr_maya",
      blocked: false,
      block_info: null,
      counters: [counter("requests", "per_month", 351), counter("requests", "per_month", 900, "2026-11-01T00:00:00Z"), counter("cost_usd", "per_month", 0.98)],
    },
    ...over,
  });

  it("puts each live counter against its limit and ignores past buckets", () => {
    state.quota = quota();
    renderAt("/users/usr_maya");
    expect(screen.getByText("Requests per month")).toBeInTheDocument();
    expect(screen.getByText("351")).toBeInTheDocument();
    expect(screen.getByText("/ 600")).toBeInTheDocument();
    expect(screen.queryByText("900")).not.toBeInTheDocument();
    expect(screen.getByText("of $1.25")).toBeInTheDocument();
    expect(screen.getByText("78% used")).toBeInTheDocument();
  });

  it("warns when the spend will reach the monthly limit before the month ends", () => {
    state.quota = quota({ effective_limits: { cost_usd: { per_month: { limit: 1 } } } });
    renderAt("/users/usr_maya");
    expect(screen.getByText("Limit in 1 d")).toBeInTheDocument();
  });

  it("says why a blocked user is blocked", () => {
    state.quota = quota({
      usage: {
        user_id: "usr_maya",
        blocked: true,
        block_info: { until: future(3_600_000), reason: "plan", metric: "requests", window: "per_month", limit: 600, actual: 600 },
        counters: [counter("requests", "per_month", 600)],
      },
    });
    renderAt("/users/usr_maya");
    expect(screen.getByRole("alert")).toHaveTextContent("Blocked by their plan.");
    expect(screen.getByRole("alert")).toHaveTextContent("Requests per month reached 600 of 600.");
    expect(screen.getByText("Blocked")).toBeInTheDocument();
  });

  it("says a plan can be set ahead for a user the gateway has not seen", async () => {
    const auth = await import("@/lib/api/auth");
    const spy = vi.spyOn(auth, "useAdminUser").mockReturnValue({ isLoading: false, data: null } as never);
    state.quota = quota();
    renderAt("/users/usr_new");
    expect(screen.getByText("Not seen yet")).toBeInTheDocument();
    expect(screen.getByText("Their plan and wallet can be set before their first call.")).toBeInTheDocument();
    spy.mockRestore();
  });

  it("shows the wallet with what was used", () => {
    state.quota = quota({ overage_balance_usd: 18.5, overage_granted_total_usd: 25 });
    renderAt("/users/usr_maya");
    expect(screen.getByText("$18.50")).toBeInTheDocument();
    expect(screen.getByText("$6.50 used")).toBeInTheDocument();
    expect(screen.getByText("$25.00 added in total")).toBeInTheDocument();
  });
});
