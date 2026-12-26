import { describe, it, expect, vi, beforeAll } from "vitest";
import { render, screen, fireEvent } from "@testing-library/react";
import { ProviderCatalogPicker, filterCatalog, host } from "./ProviderCatalogPicker";
import type { CatalogProvider } from "@/lib/api/providerCatalog";

const p = (o: Partial<CatalogProvider>): CatalogProvider => ({
  slug: "x", name: "X", group: "lab", compat: "openai_compat", base_url: "https://api.x.test/v1", env_var: "X_API_KEY", keys_url: "", docs_url: "", auth: "api_key", added: false, proven: { date: "2026-12-26", model: "x-1", features: ["chat", "stream"] }, ...o,
});
const rows = [
  p({ slug: "groq", name: "Groq", group: "inference", base_url: "https://api.groq.com/openai/v1" }),
  p({ slug: "openai", name: "OpenAI", added: true, base_url: "https://api.openai.com/v1" }),
  p({ slug: "ollama", name: "Ollama", group: "local", base_url: "http://localhost:11434/v1", auth: "none", env_var: "", proven: { date: "2026-12-26", model: "qwen2.5:7b", features: ["chat", "stream", "tools"] } }),
];
vi.mock("@/lib/api/providerCatalog", async (orig) => ({ ...(await orig<object>()), useProviderCatalog: () => ({ isLoading: false, error: null, data: { providers: rows } }) }));

beforeAll(() => {
  globalThis.ResizeObserver = class { observe() {} disconnect() {} unobserve() {} } as unknown as typeof ResizeObserver;
});

describe("ProviderCatalogPicker", () => {
  it("finds a provider by name, kind or address", () => {
    expect(filterCatalog(rows, "groq", "all").map((r) => r.slug)).toEqual(["groq"]);
    expect(filterCatalog(rows, "localhost", "all").map((r) => r.slug)).toEqual(["ollama"]);
    expect(filterCatalog(rows, "", "local").map((r) => r.slug)).toEqual(["ollama"]);
    expect(host("https://api.groq.com/openai/v1")).toBe("api.groq.com");
  });

  it("hands over the picked provider and keeps an added one out of reach", () => {
    const picked: CatalogProvider[] = [];
    let custom = 0;
    render(<ProviderCatalogPicker onPick={(x) => picked.push(x)} onCustom={() => custom++} />);
    expect(screen.getByPlaceholderText("Search 3 providers…")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /OpenAI/ })).toBeDisabled();
    expect(screen.getByRole("button", { name: /OpenAI/ })).toHaveTextContent("Added");
    fireEvent.click(screen.getByRole("button", { name: /Groq/ }));
    expect(picked.map((x) => x.slug)).toEqual(["groq"]);
    fireEvent.change(screen.getByLabelText("Search providers"), { target: { value: "nothing-like-this" } });
    expect(screen.getByText(/No provider matches/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /set up by hand/ }));
    expect(custom).toBe(1);
  });

  it("shows what each provider was proven to do", () => {
    render(<ProviderCatalogPicker onPick={() => {}} onCustom={() => {}} />);
    const card = screen.getByRole("button", { name: /Ollama/ });
    expect(card).toHaveTextContent("Tools");
    expect(card.querySelector("[title]")).toHaveAttribute("title", "Proven through the gateway on 2026-12-26 with qwen2.5:7b");
    expect(screen.getByRole("button", { name: /Groq/ })).not.toHaveTextContent("Tools");
  });

  it("lists an untested provider and says it is not tested", () => {
    rows.push(p({ slug: "fresh", name: "Fresh", proven: undefined }));
    render(<ProviderCatalogPicker onPick={() => {}} onCustom={() => {}} />);
    const card = screen.getByRole("button", { name: /Fresh/ });
    expect(card).toHaveTextContent("Not tested yet");
    expect(screen.getByRole("button", { name: /Ollama/ })).not.toHaveTextContent("Not tested yet");
    rows.pop();
  });
});
