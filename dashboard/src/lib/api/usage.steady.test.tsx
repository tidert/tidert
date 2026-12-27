import { describe, it, expect, vi } from "vitest";
import { renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";

let release: () => void = () => {};
vi.mock("@/lib/api/client", () => ({
  api: (path: string) =>
    path.includes("2026-11-27T10%3A01")
      ? new Promise((resolve) => { release = () => resolve({ series: [{ date: "2026-11-27", value: 2 }], totals: { requests: 2 } }); })
      : path.includes("/by-user/bob/")
        ? new Promise(() => {})
        : Promise.resolve({ series: [{ date: "2026-11-27", value: 1 }], totals: { requests: 1 } }),
}));

import { useUsageSummary, useUsageTimeline, useUsageUserApps } from "./usage";

const wrap = () => {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return ({ children }: { children: ReactNode }) => <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
};

const minute = (m: string) => ({ from: `2026-10-28T10:${m}:00.000Z`, to: `2026-11-27T10:${m}:00.000Z` });

describe("the previous period, which moves with the clock every minute", () => {
  it("keeps its spend curve on screen while the next minute's is read, instead of dropping it", async () => {
    const { result, rerender } = renderHook(({ span }) => useUsageTimeline("cost_usd", span), { wrapper: wrap(), initialProps: { span: minute("00") } });
    await waitFor(() => expect(result.current.data?.series[0].value).toBe(1));
    rerender({ span: minute("01") });
    expect(result.current.data?.series[0].value).toBe(1);
    release();
    await waitFor(() => expect(result.current.data?.series[0].value).toBe(2));
  });

  it("keeps its totals while the next minute's are read, so the comparisons do not blink", async () => {
    const { result, rerender } = renderHook(({ span }) => useUsageSummary(span), { wrapper: wrap(), initialProps: { span: minute("00") } });
    await waitFor(() => expect(result.current.data).toBeDefined());
    rerender({ span: minute("01") });
    expect(result.current.data).toBeDefined();
    release();
  });

  it("never shows one user's figures while another user's are read", async () => {
    const { result, rerender } = renderHook(({ user }) => useUsageUserApps(user, 30), { wrapper: wrap(), initialProps: { user: "alice" } });
    await waitFor(() => expect(result.current.data).toBeDefined());
    rerender({ user: "bob" });
    expect(result.current.data).toBeUndefined();
  });
});
