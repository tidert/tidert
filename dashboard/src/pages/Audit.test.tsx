import { describe, it, expect, vi, beforeAll } from "vitest";
import { render, screen, within, fireEvent } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import Audit, { action, outcome } from "./Audit";
import type { AuditEntry } from "@/lib/api/audit";

const filters: Record<string, unknown>[] = [];
const iso = (s: number) => new Date(Date.now() - s * 1000).toISOString();
const entry = (o: Partial<AuditEntry>): AuditEntry => ({
  id: 1, at: iso(60), actor_id: "admin", actor_email: "", actor_kind: "admin_key", method: "PATCH", route: "/admin/credentials/{cred_id}",
  path: "/admin/credentials/c1", target_kind: "credentials", target_id: "c1", fields: [], status: 200, duration_ns: 2_500_000,
  ip: "10.0.0.7", user_agent: "curl/8", instance_id: "gw-1/42", ...o,
});
const entries = [
  entry({ id: 3, method: "POST", route: "/admin/models", path: "/admin/models", target_kind: "models", target_id: "", actor_id: "", actor_kind: "", status: 401, fields: ["alias", "api_key"] }),
  entry({ id: 2, actor_id: "u7", actor_email: "ops@example.com", actor_kind: "access", fields: ["enabled", "label", "priority", "weight", "api_key"] }),
  entry({ id: 1, method: "POST", route: "/v1/api-keys/{id}/rotate", path: "/v1/api-keys/k9/rotate", target_kind: "api-keys", target_id: "k9" }),
];

vi.mock("@/lib/api/audit", () => ({
  useAuditSummary: () => ({ isSuccess: true, data: { total: 3, failed: 1, actors: [{ value: "admin", label: "", n: 2 }, { value: "u7", label: "ops@example.com", n: 1 }], targets: [{ value: "credentials", label: "credentials", n: 1 }] } }),
  useAuditLog: (_s: unknown, f: Record<string, unknown>) => {
    filters.push(f);
    return { data: { entries: f.failed ? entries.slice(0, 1) : entries, next_cursor: "1" }, isLoading: false, isFetching: false, error: null };
  },
}));
vi.mock("@/lib/api/usage", () => ({
  useAuditTimeline: () => ({ isLoading: false, data: { events: [{ ts: iso(3600), kind: "plan_change", subkind: "upgrade", actor_id: "stripe", user_id: "u7", summary: "Upgrade: free → pro", details: { reason: "checkout" } }] } }),
}));
vi.mock("@/lib/api/auth", () => ({ useUserDirectory: () => ({ data: new Map([["u7", { id: "u7", email: "ops@example.com" }]]) }) }));

beforeAll(() => {
  globalThis.ResizeObserver = class { observe() {} disconnect() {} unobserve() {} } as unknown as typeof ResizeObserver;
});

describe("Audit", () => {
  it("says who did what, with the fields sent and never their values, and what was refused", () => {
    render(<MemoryRouter><Audit /></MemoryRouter>);
    const rows = screen.getAllByRole("row").slice(1);
    expect(rows[0]).toHaveTextContent("unknown caller");
    expect(rows[0]).toHaveTextContent("Tried to add models");
    expect(rows[0]).toHaveTextContent("Not signed in 401");
    expect(rows[1]).toHaveTextContent("ops@example.com");
    expect(rows[1]).toHaveTextContent("signed in");
    expect(rows[1]).toHaveTextContent("Changed credentials c1");
    expect(rows[1]).toHaveTextContent("+1");
    expect(rows[2]).toHaveTextContent("Rotate api-keys k9");
    expect(rows[2]).toHaveTextContent("admin key");
    expect(rows[2]).toHaveTextContent("Done 200");
    expect(screen.getByText(/3 changes/)).toHaveTextContent("3 changes · 1 refused");
    fireEvent.click(rows[1]);
    const detail = screen.getAllByRole("row")[3];
    expect(detail).toHaveTextContent("PATCH /admin/credentials/c1");
    expect(detail).toHaveTextContent("enabled, label, priority, weight, api_key");
    expect(detail).toHaveTextContent("took 2.5 ms");
    expect(detail).toHaveTextContent("gw-1/42");
  });

  it("asks the gateway for refused changes only, and pages with its cursor", () => {
    render(<MemoryRouter><Audit /></MemoryRouter>);
    fireEvent.click(screen.getByRole("button", { name: /Refused only/ }));
    expect(filters[filters.length - 1]).toMatchObject({ failed: true });
    fireEvent.click(screen.getByRole("button", { name: /Next/ }));
    expect(filters[filters.length - 1]).toMatchObject({ cursor: "1" });
  });

  it("keeps the plan history in its own tab", () => {
    render(<MemoryRouter><Audit /></MemoryRouter>);
    fireEvent.click(screen.getByRole("tab", { name: "Plan changes" }));
    const rows = within(screen.getByRole("table")).getAllByRole("row");
    expect(rows[1]).toHaveTextContent("Upgrade: free → pro");
    expect(rows[1]).toHaveTextContent("checkout");
  });

  it("names every action and result in plain words", () => {
    expect(action({ method: "DELETE", route: "/admin/models/{alias}", path: "", status: 204 })).toBe("Deleted");
    expect(action({ method: "DELETE", route: "/admin/models/{alias}", path: "", status: 403 })).toBe("Tried to delete");
    expect(action({ method: "POST", route: "/admin/credentials/{id}/test", path: "", status: 200 })).toBe("Test");
    expect(action({ method: "POST", route: "/v1/internal/products/{product}/users/{user_id}/extend-trial", path: "", status: 200 })).toBe("Extend trial");
    expect(outcome(500)).toEqual({ label: "Failed", ok: false });
    expect(outcome(204)).toEqual({ label: "Done", ok: true });
  });
});
