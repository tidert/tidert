import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";

const state = { providers: 0, models: [] as { alias: string }[], keys: 0 };
vi.mock("@/lib/api/config", () => ({
  useProviders: () => ({ isLoading: false, data: { count: state.providers } }),
  useModels: () => ({ isLoading: false, data: { count: state.models.length, rows: state.models } }),
}));
vi.mock("@/lib/api/apiKeys", () => ({
  useAdminApiKeys: () => ({ data: Array.from({ length: state.keys }, (_, i) => ({ id: String(i) })) }),
  useCreateApiKey: () => ({ isPending: false, mutateAsync: vi.fn() }),
}));
vi.mock("@/lib/api/client", () => ({ getApiBaseUrl: () => "http://127.0.0.1:8002" }));

import { FirstCall } from "./FirstCall";

const show = () => render(<MemoryRouter><FirstCall /></MemoryRouter>);

describe("the overview before the first call", () => {
  beforeEach(() => Object.assign(state, { providers: 0, models: [], keys: 0 }));

  it("sends a gateway with no provider back to the setup instead of a second list of steps", () => {
    show();
    expect(screen.getByText(/Finish setting up/)).toBeTruthy();
    expect(screen.getByText("No provider yet")).toBeTruthy();
    expect(screen.getByRole("link", { name: /Continue the setup/ }).getAttribute("href")).toBe("/setup");
    expect(screen.queryByText(/Add its key/)).toBeNull();
  });

  it("offers both ways to make the first call once a provider and a model exist, naming the model", () => {
    Object.assign(state, { providers: 1, models: [{ alias: "qwen2.5:7b" }] });
    show();
    expect(screen.getByText("Your gateway is ready")).toBeTruthy();
    expect(within(screen.getByRole("region", { name: "From an agent" })).getByText('tide -p "Hello"')).toBeTruthy();
    expect(within(screen.getByRole("region", { name: "From your code" })).getByRole("button", { name: /Create an API key/ })).toBeTruthy();
    expect(screen.getByRole("status")).toHaveTextContent("Waiting for the first call to qwen2.5:7b");
  });

  it("gives the curl with $TIDE_KEY when a key already exists, never asking for another", () => {
    Object.assign(state, { providers: 1, models: [{ alias: "qwen2.5:7b" }], keys: 1 });
    show();
    const code = within(screen.getByRole("region", { name: "From your code" }));
    expect(code.getByText(/Bearer \$TIDE_KEY/)).toBeTruthy();
    expect(code.getByText(/"model": "qwen2.5:7b"/)).toBeTruthy();
    expect(code.queryByRole("button", { name: /Create an API key/ })).toBeNull();
  });
});
