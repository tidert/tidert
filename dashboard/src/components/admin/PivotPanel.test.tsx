import { describe, it, expect, vi, beforeAll } from "vitest";
import { render, screen, within, fireEvent } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { PivotPanel, formatValue, formatTimeKey, PIVOT_OTHER } from "./PivotPanel";

const asked: Record<string, unknown>[] = [];
let answer: Record<string, unknown> = {};

vi.mock("@/lib/api/usage", () => ({
  useUsagePivot: (o: Record<string, unknown>) => { asked.push(o); return { isLoading: false, error: null, data: answer }; },
  useUsageByApp: () => ({ data: { apps: [{ app_id: "shop" }] } }),
}));
vi.mock("@/lib/api/auth", () => ({ useUserDirectory: () => ({ data: new Map([["u1", { id: "u1", email: "ana@example.com" }]]) }) }));
vi.mock("@/lib/api/apiKeys", () => ({ useAdminApiKeys: () => ({ data: [{ id: "k1", name: "Production", prefix: "tide_ab" }] }) }));

beforeAll(() => {
  globalThis.ResizeObserver = class { observe() {} disconnect() {} unobserve() {} } as unknown as typeof ResizeObserver;
});

function Where() {
  const l = useLocation();
  return <div data-testid="where">{l.search}</div>;
}

const mount = (url: string) =>
  render(
    <MemoryRouter initialEntries={[url]}>
      <Routes><Route path="/usage" element={<><PivotPanel span={30} periodLabel="Last 30 days" /><Where /></>} /></Routes>
    </MemoryRouter>,
  );

describe("Pivot", () => {
  it("reads every name, gathers the rest in Other and shows its true totals", () => {
    answer = {
      row: "user_id", col: "api_key_id", value: "cost_usd", unit: "usd", ratio: false,
      row_keys: ["u1", "unknown", PIVOT_OTHER], col_keys: ["k1", PIVOT_OTHER],
      cells: [{ row: "u1", col: "k1", value: 12.5 }, { row: "u1", col: PIVOT_OTHER, value: 0.004 }, { row: PIVOT_OTHER, col: "k1", value: 3 }],
      row_totals: { u1: 12.504, unknown: 0, [PIVOT_OTHER]: 3 }, col_totals: { k1: 15.5, [PIVOT_OTHER]: 0.004 },
      grand_total: 15.504, truncated: true, hidden_rows: 4, hidden_cols: 2,
    };
    mount("/usage?tab=pivot&row=user_id&col=api_key_id&value=cost_usd");
    const rows = screen.getAllByRole("row");
    expect(rows[0]).toHaveTextContent("Production");
    expect(rows[0]).toHaveTextContent("Other (2 more)");
    expect(rows[1]).toHaveTextContent("ana@example.com");
    expect(rows[1]).toHaveTextContent(/\$12[.,]50/);
    expect(rows[1]).toHaveTextContent(/\$0[.,]004(?!\d)/);
    expect(rows[2]).toHaveTextContent("not set");
    expect(rows[3]).toHaveTextContent("Other (4 more)");
    expect(screen.getByText(/gathered in Other/)).toHaveTextContent("4 more user rows and 2 more api key columns gathered in Other");
    expect(asked[asked.length - 1]).toMatchObject({ row: "user_id", col: "api_key_id", value: "cost_usd", others: true });
  });

  it("keeps the pivot in the address, so it can be shared, and swaps rows and columns", () => {
    answer = { row: "model", col: "day", value: "requests", row_keys: [], col_keys: [], cells: [], row_totals: {}, col_totals: {}, grand_total: 0, truncated: false };
    mount("/usage?tab=pivot&period=7d");
    fireEvent.click(screen.getByRole("button", { name: "Errors by provider and day" }));
    expect(screen.getByTestId("where").textContent).toBe("?tab=pivot&period=7d&row=provider&col=day&value=error_rate");
    fireEvent.click(screen.getByRole("button", { name: "Swap rows and columns" }));
    expect(screen.getByTestId("where").textContent).toContain("row=day&col=provider");
    expect(asked[asked.length - 1]).toMatchObject({ row: "day", col: "provider", value: "error_rate" });
    expect(screen.getByText(/No call in last 30 days/)).toBeInTheDocument();
  });

  it("never takes a value it does not know from the address", () => {
    answer = { row_keys: [], col_keys: [], cells: [], row_totals: {}, col_totals: {}, grand_total: 0 };
    mount("/usage?tab=pivot&row=password&col=password&value=drop");
    expect(asked[asked.length - 1]).toMatchObject({ row: "user_id", col: "app_id", value: "cost_usd" });
  });

  it("writes each unit the way people read it", () => {
    expect(formatValue("usd", 0)).toBe("$0");
    expect(formatValue("usd", 0.0042)).toMatch(/^\$0[.,]0042$/);
    expect(formatValue("ms", 0.4)).toBe("<1 ms");
    expect(formatValue("ms", 2400)).toBe("2.4 s");
    expect(formatValue("ratio", 0.206)).toBe("20.6%");
    expect(formatValue("ratio", 0.00002)).toBe("<0.01%");
    expect(formatValue("ms", null)).toBe("—");
    expect(formatValue("count", 135421)).toBe("135.4k");
    expect(formatValue("usd", 1234.5)).toMatch(/^\$1.234[.,]50$/);
    expect(formatTimeKey("hour", "2026-12-26T02:00:00Z")).toMatch(/02:00$/);
    expect(formatTimeKey("week", "2026-12-21T00:00:00Z")).toMatch(/^Week of /);
  });
});
