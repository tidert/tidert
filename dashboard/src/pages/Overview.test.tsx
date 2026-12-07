import { describe, it, expect, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import Overview from "./Overview";

const empty = { data: undefined, isLoading: false, error: null };

vi.mock("@/lib/api/config", () => ({
  useProviders: () => ({ data: { rows: [{ slug: "openai", configured: true }, { slug: "groq", configured: false }] }, isLoading: false }),
  useModels: () => ({
    data: {
      rows: [
        { alias: "fast", provider_slug: "openai", real_model_id: "gpt-4o-mini", is_custom: false },
        { alias: "cheap", provider_slug: "groq", real_model_id: "llama-3.1-8b", is_custom: false },
      ],
    },
    isLoading: false,
  }),
  useCredentials: () => ({ data: { rows: [] }, isLoading: false }),
}));
vi.mock("@/lib/api/users", () => ({ useMyQuota: () => empty }));
vi.mock("@/lib/api/auth", () => ({ useUserDirectory: () => empty }));
vi.mock("@/lib/api/usage", () => ({ useUsageLive: () => empty, useUsageAnomalies: () => empty }));
vi.mock("@/lib/api/health", () => ({ useHealthz: () => empty, useReadyz: () => empty }));
vi.mock("@/lib/api/costcap", () => ({
  useCostCap: () => empty,
  useUpdateCostCap: () => ({ mutate: vi.fn(), isPending: false }),
  useDisableCostCap: () => ({ mutate: vi.fn(), isPending: false }),
}));

describe("overview", () => {
  it("shows where each model is routed and which ones can be served", () => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter>
          <Overview />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(screen.getByText("→ openai · gpt-4o-mini")).toBeTruthy();
    expect(screen.getByText("→ groq · llama-3.1-8b")).toBeTruthy();
    expect(screen.queryByText(/undefined/)).toBeNull();
  });
});
