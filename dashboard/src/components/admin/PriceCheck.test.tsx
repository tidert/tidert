import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { PriceAlertsBanner, PriceCheckButton, PriceCheckDialog } from "./PriceCheck";

const apiMock = vi.fn();
vi.mock("@/lib/api/client", async () => {
  const actual = await vi.importActual<typeof import("@/lib/api/client")>("@/lib/api/client");
  return { ...actual, api: (...a: unknown[]) => apiMock(...a) };
});

const model = (alias: string, real: string) => ({ alias, provider_slug: "openrouter", real_model_id: real, kind: "chat", pricing_source: "auto" });
const report = {
  checked_at: "2026-11-28T12:00:00Z",
  drift_percent: 5,
  sources: [
    { name: "litellm", format: "litellm", url: "https://x", ok: true, models: 4748, fetched_at: "2026-11-28T12:00:00Z" },
    { name: "openrouter", format: "openrouter", url: "https://y", ok: false, error: "HTTP 503", models: 0, fetched_at: "2026-11-28T12:00:00Z" },
  ],
  counts: { ok: 1, missing_price: 1, differs: 1, not_found: 1 },
  models: [
    { model: model("sonnet", "anthropic/claude-sonnet-4.5"), status: "ok", diffs: [] },
    { model: model("haiku", "anthropic/claude-haiku-4.5"), status: "missing_price", diffs: [{ field: "cost_per_1k_input_tokens", current: 0, catalog: 0.001 }] },
    { model: model("gpt", "openai/gpt-4o"), status: "differs", diffs: [{ field: "cost_per_1k_output_tokens", current: 0.015, catalog: 0.01 }] },
    { model: model("own", "acme/finetune"), status: "not_found", diffs: [] },
  ],
};

function wrap(ui: React.ReactNode) {
  return render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>{ui}</QueryClientProvider>);
}

afterEach(() => apiMock.mockReset());

describe("price check", () => {
  it("shows each model's gap to the catalogs and imports only the models picked", async () => {
    apiMock.mockImplementation((path: string) => {
      if (path === "/admin/pricing/check") return Promise.resolve(report);
      if (path === "/admin/pricing/import") return Promise.resolve({ imported: [{ alias: "haiku" }], skipped: [] });
      return Promise.reject(new Error(path));
    });
    wrap(<PriceCheckDialog />);
    fireEvent.click(screen.getByRole("button", { name: /check prices/i }));
    await screen.findByText("no price");
    expect(screen.getByText("differs")).toBeTruthy();
    expect(screen.getByText("not in catalogs")).toBeTruthy();
    expect(screen.getByText(/openrouter: unreachable/)).toBeTruthy();
    expect(screen.getByText(/\$15\.00\/M/)).toBeTruthy();
    expect(screen.getByText(/\$10\.00\/M/)).toBeTruthy();
    expect(screen.queryByLabelText("select sonnet")).toBeNull();
    expect(screen.queryByLabelText("select own")).toBeNull();
    fireEvent.click(screen.getByLabelText("select haiku"));
    fireEvent.click(screen.getByRole("button", { name: /use catalog prices for 1 model/i }));
    await waitFor(() => expect(apiMock).toHaveBeenCalledWith("/admin/pricing/import", { method: "POST", body: { aliases: ["haiku"] } }));
  });

  it("warns on the models page only when the last check found wrong prices", async () => {
    apiMock.mockResolvedValue({ enabled: true, report: { checked_at: "2026-11-28T12:00:00Z", counts: {}, sources: [] }, alerts: [report.models[1], report.models[2]] });
    wrap(<PriceAlertsBanner />);
    await screen.findByText(/2 models priced differently/);
    expect(screen.getByText(/1 with no price at all/)).toBeTruthy();
  });

  it("stays silent when every price matches", async () => {
    apiMock.mockResolvedValue({ enabled: true, report: null, alerts: [] });
    const { container } = wrap(<PriceAlertsBanner />);
    await waitFor(() => expect(apiMock).toHaveBeenCalled());
    expect(container.textContent).toBe("");
  });

  it("shows nothing when the gateway's price catalogs are off", async () => {
    apiMock.mockResolvedValue({ enabled: false, report: null, alerts: [] });
    const { container } = wrap(
      <>
        <PriceCheckButton />
        <PriceAlertsBanner />
      </>,
    );
    await waitFor(() => expect(apiMock).toHaveBeenCalledWith("/admin/pricing/alerts"));
    expect(container.textContent).toBe("");
    expect(apiMock).not.toHaveBeenCalledWith("/admin/pricing/check");
  });
});
