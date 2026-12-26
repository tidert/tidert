import { describe, it, expect, vi, beforeAll } from "vitest";
import { render, screen, within, fireEvent } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import Compare, { Results, money, duration, rankProviders } from "./Compare";
import type { CompareProvider, CompareResult, CompareRow } from "@/lib/api/compare";

const calls: { source: string; candidates: string[] }[] = [];

const row = (o: Partial<CompareRow>): CompareRow => ({
  alias: "x", provider: "p", real_model_id: "m", found: true, priced: true, is_source: false,
  cost_usd: 1, chat_cost_usd: 1, audio_cost_usd: 0, delta_usd: 0, delta_pct: 0, cost_per_request_usd: 0.01,
  token_multiplier: 1, has_price_tiers: false, observed: null, ...o,
});

const prov = (o: Partial<CompareProvider>): CompareProvider => ({
  model: "big", provider: "p", requests: 50, share: 0.5, errors: 0, error_rate: 0, handed_off: 0,
  p50_latency_ms: 1000, p95_latency_ms: 2000, first_token_calls: 50, first_token_p50_ms: 300, first_token_p95_ms: 600, output_tokens_per_second: 80, ...o,
});

const providers = [
  prov({ provider: "slowco", p50_latency_ms: 2400, p95_latency_ms: 9000, first_token_p50_ms: 900, output_tokens_per_second: 40, errors: 5, error_rate: 0.1, handed_off: 3 }),
  prov({ provider: "quickco", p50_latency_ms: 800, p95_latency_ms: 1500, first_token_p50_ms: 200, output_tokens_per_second: 120 }),
  prov({ model: "small", provider: "tiny", requests: 2, share: 1, p50_latency_ms: 50, first_token_p50_ms: null, first_token_p95_ms: null, output_tokens_per_second: null }),
];

const result: CompareResult = {
  source: "big", days: 30, from: "", until: "", user_id: null, app_id: null,
  volume: { requests: 101, cache_hits: 1, transcriptions: 0, prompt_tokens: 5000, completion_tokens: 900, non_cached_input_tokens: 3000, cache_read_tokens: 2000, cache_write_tokens: 0, audio_seconds: 0, audio_minutes: 0, requests_above_a_price_tier: 4, billed_cost_usd: 12, first_call_at: null, last_call_at: null, users: 3, apps: 2, errors: 2 },
  actual_cost_usd: 12,
  source_list_cost_usd: 10,
  candidates: [
    row({ alias: "big", is_source: true, cost_usd: 10, delta_usd: 0, delta_pct: 0, observed: { requests: 100, avg_latency_ms: 2400, error_rate: 0.02 } }),
    row({ alias: "dear", cost_usd: 25, delta_usd: 15, delta_pct: 150 }),
    row({ alias: "small", cost_usd: 2.5, delta_usd: -7.5, delta_pct: -75, has_price_tiers: true, token_multiplier: 3 }),
    row({ alias: "unpriced", priced: false, cost_usd: null, delta_usd: null, delta_pct: null, cost_per_request_usd: null }),
    row({ alias: "typo", found: false, priced: false, provider: null, real_model_id: null, cost_usd: null, delta_usd: null, delta_pct: null, cost_per_request_usd: null }),
  ],
  providers,
};

vi.mock("@/lib/api/config", () => ({
  useModels: () => ({ data: { rows: [
    { alias: "big", provider_slug: "p", real_model_id: "b", cost_per_1k_input_tokens: 0.003, cost_per_1k_output_tokens: 0.015, cost_per_1k_cache_read_tokens: 0, cost_per_minute_audio: 0 },
    { alias: "small", provider_slug: "p", real_model_id: "s", cost_per_1k_input_tokens: 0.0002, cost_per_1k_output_tokens: 0.0008, cost_per_1k_cache_read_tokens: 0, cost_per_minute_audio: 0 },
    { alias: "unpriced", provider_slug: "p", real_model_id: "u", cost_per_1k_input_tokens: 0, cost_per_1k_output_tokens: 0, cost_per_1k_cache_read_tokens: 0, cost_per_minute_audio: 0 },
  ] } }),
}));
vi.mock("@/lib/api/usage", () => ({
  useUsageTopModels: () => ({ isSuccess: true, data: { models: [{ model: "big", requests: 101 }] } }),
  useUsageByApp: () => ({ data: { apps: [] } }),
}));
vi.mock("@/lib/api/auth", () => ({ useUserDirectory: () => ({ data: new Map() }) }));
vi.mock("@/lib/api/compare", () => ({
  useCompare: (o: { source: string; candidates: string[] }) => {
    calls.push(o);
    return { data: o.source && o.candidates.length ? result : undefined, isFetching: false, error: null };
  },
}));

beforeAll(() => {
  globalThis.ResizeObserver = class { observe() {} disconnect() {} unobserve() {} } as unknown as typeof ResizeObserver;
});

describe("Compare", () => {
  it("starts from the busiest model and compares it with every priced model, never one without a price", () => {
    render(<MemoryRouter><Compare /></MemoryRouter>);
    const last = calls[calls.length - 1];
    expect(last.source).toBe("big");
    expect(last.candidates).toEqual(["small"]);
    const chips = screen.getByRole("region", { name: "Candidates" });
    fireEvent.click(within(chips).getByRole("button", { name: /unpriced/ }));
    expect(calls[calls.length - 1].candidates).toEqual(["small", "unpriced"]);
    fireEvent.click(within(chips).getByRole("button", { name: /^Clear$/ }));
    expect(screen.getByText("Pick at least one candidate.")).toBeInTheDocument();
  });

  it("ranks by cost, names the saving, and never shows a model without a price as free", () => {
    render(<Results data={result} />);
    const rows = within(screen.getAllByRole("table")[0]).getAllByRole("row").slice(1);
    expect(rows.map((r) => r.querySelector("td span")?.textContent)).toEqual(["small", "big", "dear", "unpriced", "typo"]);
    expect(within(rows[0]).getByText("cheapest")).toBeInTheDocument();
    expect(within(rows[0]).getByText("−$7.50")).toBeInTheDocument();
    expect(within(rows[0]).getByText("tiers")).toBeInTheDocument();
    expect(within(rows[0]).getByText("×3")).toBeInTheDocument();
    expect(within(rows[0]).getByText("no traffic")).toBeInTheDocument();
    expect(within(rows[1]).getByText("current")).toBeInTheDocument();
    expect(within(rows[1]).getByText("2.4 s")).toBeInTheDocument();
    expect(within(rows[3]).getByText("no price set")).toBeInTheDocument();
    expect(within(rows[4]).getByText("not in the catalogue")).toBeInTheDocument();
    expect(rows[3].textContent).not.toContain("$0");
    expect(screen.getByText(/would have cost/).parentElement).toHaveTextContent("small would have cost $7.50 less (75.0%) on this traffic. It served none of your calls yet");
    expect(screen.getByText("Billed").parentElement).toHaveTextContent("$12.00");
    expect(screen.getByText("At today's prices").parentElement).toHaveTextContent("$10.00");
    expect(screen.getAllByText("Calls")[0].parentElement).toHaveTextContent("1 from cache · 2 errors · 4 above a price tier");
  });

  it("says so when the current model is already the cheapest", () => {
    const cheapest = { ...result, candidates: [result.candidates[0], result.candidates[1]] };
    render(<Results data={cheapest} />);
    expect(screen.getByText(/is already the cheapest/)).toBeInTheDocument();
    expect(screen.queryByText("cheapest")).toBeNull();
  });

  it("formats money without hiding small amounts", () => {
    expect(money(0)).toBe("$0");
    expect(money(0.0000123)).toBe("$0.000012");
    expect(money(0.0423)).toBe("$0.0423");
    expect(money(-7.5)).toBe("−$7.50");
    expect(money(12345)).toBe(`$${(12345).toLocaleString(undefined, { maximumFractionDigits: 0 })}`);
  });

  it("shows which provider is fastest and most reliable, and never ranks one on a couple of calls", () => {
    render(<Results data={result} />);
    const speed = screen.getByRole("region", { name: "Speed and reliability" });
    const rows = within(speed).getAllByRole("row").slice(1);
    expect(rows.map((r) => r.querySelectorAll("td span")[2]?.textContent)).toEqual(["tiny", "quickco", "slowco"]);
    expect(rows[0]).toHaveTextContent("few calls");
    expect(within(rows[0]).queryByText("fastest")).toBeNull();
    for (const t of ["fastest", "quickest first token", "most tokens/s"]) expect(within(rows[1]).getByText(t)).toBeInTheDocument();
    expect(rows[2]).toHaveTextContent("3 calls handed to another provider");
    expect(rows[2]).toHaveTextContent("10.0%");
    fireEvent.click(within(speed).getByRole("button", { name: /Tokens\/s/ }));
    const sorted = within(speed).getAllByRole("row").slice(1);
    expect(sorted[0]).toHaveTextContent("quickco");
    expect(sorted[2]).toHaveTextContent("tiny");
    fireEvent.change(within(speed).getByLabelText("Minimum calls to rank"), { target: { value: "1" } });
    expect(within(speed).getAllByText("fastest")[0].closest("tr")).toHaveTextContent("tiny");
  });

  it("ranks only with something to compare", () => {
    expect(rankProviders([prov({})], 1).fastest).toBeNull();
    expect(rankProviders([prov({ provider: "a", error_rate: 0.2 }), prov({ provider: "b", error_rate: 0 })], 1).reliable).toBe("big/b");
    expect(duration(null)).toBe("—");
    expect(duration(850)).toBe("850 ms");
    expect(duration(0)).toBe("<1 ms");
    expect(duration(2400)).toBe("2.4 s");
    expect(duration(42000)).toBe("42 s");
  });
});
