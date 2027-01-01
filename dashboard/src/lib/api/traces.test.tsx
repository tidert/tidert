import { describe, expect, it, vi } from "vitest";
import { renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";

const calledPaths: string[] = [];

vi.mock("@/lib/api/client", () => ({
  GatewayApiError: class extends Error {},
  api: (path: string) => {
    calledPaths.push(path);
    return Promise.resolve({ causes: [], items: [], spans: 0, complete: true, content_kept: false });
  },
}));

import { useFailureOccurrences, useTraceFailures } from "./traces";

const wrap = () => {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return ({ children }: { children: ReactNode }) => <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
};

describe("failure trace queries", () => {
  it("forwards app_id to /admin/traces/failures and /admin/traces/failures/occurrences", async () => {
    calledPaths.length = 0;
    const { result: f } = renderHook(() => useTraceFailures(24, "support"), { wrapper: wrap() });
    await waitFor(() => expect(f.current.isSuccess).toBe(true));

    const { result: o } = renderHook(
      () =>
        useFailureOccurrences(
          { kind: "tool", step: "billing.lookup_invoice", code: "unavailable", message: "Invoice service unavailable" },
          24,
          { appId: "support", user: "u-ada" },
        ),
      { wrapper: wrap() },
    );
    await waitFor(() => expect(o.current.isSuccess).toBe(true));

    expect(calledPaths).toContain("/admin/traces/failures?hours=24&app_id=support");
    const occUrl = calledPaths.find((p) => p.startsWith("/admin/traces/failures/occurrences?"));
    expect(occUrl).toBeDefined();
    const qs = new URLSearchParams(occUrl!.split("?")[1]);
    expect(qs.get("app_id")).toBe("support");
    expect(qs.get("user_id")).toBe("u-ada");
  });
});
