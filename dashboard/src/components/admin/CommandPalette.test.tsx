import { describe, it, expect, vi } from "vitest";
import { render, screen, fireEvent } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { CommandPalette, openCommandPalette } from "./CommandPalette";
import { act } from "react";

vi.mock("@/lib/api/usage", async (orig) => ({
  ...(await orig<typeof import("@/lib/api/usage")>()),
  useUsageByApp: () => ({ data: { apps: [{ app_id: "support-bot" }] } }),
}));
vi.mock("@/lib/api/auth", async (orig) => ({
  ...(await orig<typeof import("@/lib/api/auth")>()),
  useUserDirectory: () => ({ data: new Map([["u1", { id: "u1", email: "ada@example.com", display_name: "Ada", plan_id: "pro" }]]) }),
}));
vi.mock("@/lib/api/config", async (orig) => ({
  ...(await orig<typeof import("@/lib/api/config")>()),
  useModels: () => ({ data: { rows: [{ alias: "claude-sonnet", provider_slug: "anthropic", real_model_id: "claude-sonnet-5-6" }] } }),
}));
vi.mock("@/lib/api/alerts", () => ({ useAlerts: () => ({ data: { rules: [] } }) }));

function Where() {
  const l = useLocation();
  return <output data-testid="where">{l.pathname + l.search}</output>;
}

const setup = () => {
  Element.prototype.scrollIntoView = () => {};
  globalThis.ResizeObserver = class { observe() {} disconnect() {} unobserve() {} } as unknown as typeof ResizeObserver;
  render(<MemoryRouter><CommandPalette /><Where /></MemoryRouter>);
};
const type = (v: string) => fireEvent.change(screen.getByPlaceholderText(/Search pages/), { target: { value: v } });
const names = () => screen.getAllByRole("option").map((o) => o.textContent);

describe("Command palette", () => {
  it("opens with Ctrl K and lists every page before anything is typed", () => {
    setup();
    expect(screen.queryByRole("dialog")).toBeNull();
    fireEvent.keyDown(window, { key: "k", ctrlKey: true });
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(names()).toEqual(expect.arrayContaining(["OverviewMonitor", "TracesMonitor", "TiersCredentials"]));
    expect(names().some((n) => n?.includes("ada@example.com"))).toBe(false);
  });

  it("finds a user by email, a model by alias and an app, and opens the one picked", () => {
    setup();
    act(() => openCommandPalette());
    type("ada");
    expect(names()).toEqual(["ada@example.compro"]);
    fireEvent.keyDown(screen.getByPlaceholderText(/Search pages/), { key: "Enter" });
    expect(screen.getByTestId("where").textContent).toBe("/users/u1");
    expect(screen.queryByRole("dialog")).toBeNull();

    act(() => openCommandPalette());
    type("sonnet");
    expect(names()).toEqual(["claude-sonnetanthropic"]);
    fireEvent.click(screen.getByRole("option"));
    expect(screen.getByTestId("where").textContent).toBe("/models?q=claude-sonnet");

    act(() => openCommandPalette());
    type("support");
    fireEvent.click(screen.getByRole("option", { name: /support-bot/ }));
    expect(screen.getByTestId("where").textContent).toBe("/apps/support-bot");
  });

  it("opens a pasted trace id, and says so when nothing matches", () => {
    setup();
    act(() => openCommandPalette());
    type("4BF92F3577B34DA6A3CE929D0E0E4736");
    fireEvent.click(screen.getByRole("option", { name: /Open trace 4bf92f3577b3/ }));
    expect(screen.getByTestId("where").textContent).toBe("/traces/4bf92f3577b34da6a3ce929d0e0e4736");

    act(() => openCommandPalette());
    type("zzzz");
    expect(screen.getByText("Nothing matches “zzzz”")).toBeInTheDocument();
  });
});
