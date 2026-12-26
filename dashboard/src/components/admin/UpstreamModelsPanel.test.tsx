import { describe, it, expect, vi, beforeAll } from "vitest";
import { render, screen, fireEvent, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { UpstreamModelsPanel } from "./UpstreamModelsPanel";

const sent: unknown[] = [];
vi.mock("@/lib/api/config", () => ({
  useUpstreamModels: () => ({ isLoading: false, isError: false, data: { rows: [{ id: "llama-3.3-70b" }, { id: "qwen-3-32b" }, { id: "whisper-x" }] } }),
  useModels: () => ({ data: { rows: [{ alias: "qwen-3-32b" }] } }),
}));
vi.mock("@/lib/api/pricing", () => ({
  useAddProviderModels: () => ({
    isPending: false,
    mutateAsync: async (b: unknown) => {
      sent.push(b);
      return { added: [{ alias: "llama-3.3-70b", routes: 1, priced: true }, { alias: "whisper-x", routes: 1, priced: false, reason: "not in the price catalogs" }], skipped: [] };
    },
  }),
}));
vi.mock("sonner", () => ({ toast: { success: () => {}, error: () => {} } }));

beforeAll(() => {
  globalThis.ResizeObserver = class { observe() {} disconnect() {} unobserve() {} } as unknown as typeof ResizeObserver;
});

describe("UpstreamModelsPanel", () => {
  it("adds the chosen models in one go and says which still need a price", async () => {
    render(<MemoryRouter><UpstreamModelsPanel slug="groq" canAdd /></MemoryRouter>);
    expect(screen.getByLabelText("Choose qwen-3-32b")).toBeDisabled();
    expect(screen.getByRole("button", { name: "Choose models to add" })).toBeDisabled();
    fireEvent.click(screen.getByLabelText("Choose llama-3.3-70b"));
    fireEvent.click(screen.getByLabelText("Choose whisper-x"));
    fireEvent.click(screen.getByRole("button", { name: "Add 2 models" }));
    await waitFor(() => expect(screen.getByText("priced")).toBeInTheDocument());
    expect(sent).toEqual([{ slug: "groq", models: ["llama-3.3-70b", "whisper-x"] }]);
    expect(screen.getByText("no price yet: not in the price catalogs")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Set the missing prices on Models" })).toHaveAttribute("href", "/models");
  });
});
