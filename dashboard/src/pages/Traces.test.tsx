import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, fireEvent, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import TracesList from "./TracesList";
import TraceDetail from "./TraceDetail";
import { GatewayApiError } from "@/lib/api/client";
import type { TraceSpan } from "@/lib/api/traces";

const T = "4bf92f3577b34da6a3ce929d0e0e4736";
const ms = (n: number) => 1_800_000_000_000_000_000 + n * 1e6;
const sp = (id: string, parent: string | undefined, name: string, a: number, b: number, extra: Partial<TraceSpan> = {}): TraceSpan => ({
  trace_id: T, span_id: id, parent_span_id: parent, service: "tide", name, start_ns: ms(a), end_ns: ms(b), status_code: 0, is_error: false, cost_usd: 0, attributes: {}, ...extra,
});
const spans: TraceSpan[] = [
  sp("root", undefined, "agent turn", 0, 9000, { session_id: "s1", app_id: "support", attributes: { "tide.agent_id": "assistant", "tide.turn_id": "t" } }),
  sp("m1", "root", "chat anthropic/claude-sonnet-5.5", 0, 2000, { service: "gateway", cost_usd: 0.13, attributes: { "gen_ai.request.model": "anthropic/claude-sonnet-5.5", "gen_ai.usage.input_tokens": 61000, "gen_ai.usage.output_tokens": 3400, "gateway.usage.cache_read_tokens": 27000, "gateway.served_by": "anthropic" } }),
  sp("spawn", "root", "tool agent_spawn.agent", 2100, 8000),
  sp("w", "root", "agent turn", 2110, 7000, { attributes: { "tide.agent_id": "mail_writer", "tide.turn_id": "t2" } }),
  sp("wd", "w", "tool mcp.gmail_create_draft", 3000, 3500, { is_error: true, status_message: "Write this mail in English" }),
];

const state = { list: {} as Record<string, unknown>, detail: {} as Record<string, unknown> };
vi.mock("@/lib/api/traces", async (orig) => {
  const real = await orig<typeof import("@/lib/api/traces")>();
  return { ...real, useTraces: () => state.list, useTrace: () => state.detail };
});

beforeEach(() => {
  Object.defineProperty(window, "matchMedia", { writable: true, value: () => ({ matches: true, addEventListener: () => {}, removeEventListener: () => {} }) });
  globalThis.ResizeObserver = class { observe() {} disconnect() {} unobserve() {} } as unknown as typeof ResizeObserver;
});

describe("Traces list", () => {
  it("tells how to turn traces on when the gateway does not store them", () => {
    state.list = { isLoading: false, error: new GatewayApiError(404, {}), data: undefined, refetch: vi.fn() };
    render(<MemoryRouter><TracesList /></MemoryRouter>);
    expect(screen.getByText(/not stored on this gateway/i)).toBeInTheDocument();
    expect(screen.getByText(/TIDE_GATEWAY_TRACES=true/)).toBeInTheDocument();
  });

  it("lists traces with their cost and links each to its waterfall and session", () => {
    state.list = {
      isLoading: false, error: null, isFetching: false, refetch: vi.fn(),
      data: { has_more: true, next_cursor: "1:abc", items: [{ trace_id: T, name: "agent turn", service: "tide", app_id: "support", session_id: "s1", start_ns: ms(0), end_ns: ms(9000), spans: 5, errors: 1, cost_usd: 0.131 }] },
    };
    render(<MemoryRouter><TracesList /></MemoryRouter>);
    expect(screen.getByRole("link", { name: "agent turn" })).toHaveAttribute("href", `/traces/${T}`);
    expect(screen.getByRole("link", { name: "s1" })).toHaveAttribute("href", "/sessions/s1");
    expect(screen.getByText("$0.13")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /next/ })).toBeEnabled();
    expect(screen.getByRole("button", { name: /previous/ })).toBeDisabled();
  });
});

describe("Trace detail", () => {
  it("draws the waterfall and opens a step's card with its cost, cache and error", () => {
    state.detail = { isLoading: false, error: null, data: { trace_id: T, spans, truncated: false }, refetch: vi.fn() };
    render(
      <MemoryRouter initialEntries={[`/traces/${T}`]}>
        <Routes><Route path="/traces/:traceId" element={<TraceDetail />} /></Routes>
      </MemoryRouter>,
    );
    const tree = screen.getByRole("tree", { name: "Trace steps" });
    expect(within(tree).getByText("assistant")).toBeInTheDocument();
    expect(within(tree).getByText("Delegate")).toBeInTheDocument();
    expect(within(tree).getByText("mail_writer")).toBeInTheDocument();
    expect(within(tree).getByText("ended on an error")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open the session" })).toHaveAttribute("href", "/sessions/s1");

    fireEvent.click(within(tree).getByText("Model call").closest("[role=treeitem]")!);
    const card = screen.getByRole("dialog", { name: "Step Model call" });
    expect(within(card).getByText("$0.13")).toBeInTheDocument();
    expect(within(card).getByText(/44% of the input read back/)).toBeInTheDocument();
    expect(within(card).getByText("anthropic")).toBeInTheDocument();

    fireEvent.click(within(tree).getByText("gmail_create_draft").closest("[role=treeitem]")!);
    expect(within(screen.getByRole("dialog")).getByText("Write this mail in English")).toBeInTheDocument();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("filters to the errors and the path that leads to them", () => {
    state.detail = { isLoading: false, error: null, data: { trace_id: T, spans, truncated: false }, refetch: vi.fn() };
    render(
      <MemoryRouter initialEntries={[`/traces/${T}`]}>
        <Routes><Route path="/traces/:traceId" element={<TraceDetail />} /></Routes>
      </MemoryRouter>,
    );
    fireEvent.click(screen.getByRole("button", { name: "Errors only" }));
    const tree = screen.getByRole("tree", { name: "Trace steps" });
    expect(within(tree).queryByText("Model call")).not.toBeInTheDocument();
    expect(within(tree).getByText("gmail_create_draft")).toBeInTheDocument();
  });
});
