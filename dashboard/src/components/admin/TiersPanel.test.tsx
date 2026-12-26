import { describe, it, expect, vi } from "vitest";
import { render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { TiersPanel } from "./TiersPanel";
import type { CredentialRow } from "@/lib/api/config";
import type { Plan } from "@/lib/api/types";

vi.mock("@/lib/api/categories", async (orig) => ({
  ...(await orig<typeof import("@/lib/api/categories")>()),
  useCredentialCategories: () => ({
    isLoading: false,
    data: {
      rows: [
        { slug: "free", name: "Free tier", description: "", display_order: 10, fails_before_block: 1, default_cooldown_s: 30, max_attempts: 10, auto_race: true, race_after_ms: 0, first_token_timeout_ms: 30000, response_timeout_ms: 300000, max_inflight: 0 },
        { slug: "pro", name: "Pro tier", description: "", display_order: 20, fails_before_block: 3, default_cooldown_s: 120, max_attempts: 3, auto_race: false, race_after_ms: 0, first_token_timeout_ms: 0, response_timeout_ms: 300000, max_inflight: 8 },
      ],
    },
  }),
  useCreateCredentialCategory: () => ({ mutateAsync: vi.fn() }),
  usePatchCredentialCategory: () => ({ mutateAsync: vi.fn() }),
  useDeleteCredentialCategory: () => ({ mutateAsync: vi.fn() }),
}));

const cred = (id: string, category: string | null) => ({ id, category }) as unknown as CredentialRow;
const plan = (id: string, allowed: string[] | null) => ({ id, name: id, allowed_categories: allowed }) as unknown as Plan;

describe("Tiers", () => {
  it("says for each tier how many keys it holds, which plans can use them and what happens when one fails", () => {
    render(
      <MemoryRouter>
        <TiersPanel creds={[cred("a", "free"), cred("b", "free"), cred("c", "pro"), cred("d", null)]} plans={[plan("starter", ["free"]), plan("business", ["pro"])]} />
      </MemoryRouter>,
    );
    const free = screen.getByRole("region", { name: "Tier Free tier" });
    expect(within(free).getByText("2")).toBeInTheDocument();
    expect(within(free).getByText("starter")).toBeInTheDocument();
    expect(within(free).getByText("after 1 error in a row")).toBeInTheDocument();
    expect(within(free).getByText("up to 10")).toBeInTheDocument();
    expect(within(free).getByText("at once")).toBeInTheDocument();

    const pro = screen.getByRole("region", { name: "Tier Pro tier" });
    expect(within(pro).getByText("2 min")).toBeInTheDocument();
    expect(within(pro).getByText("no limit")).toBeInTheDocument();
    expect(within(pro).getByText("8")).toBeInTheDocument();

    const none = screen.getByRole("region", { name: "Tier No tier" });
    expect(within(none).getByText("1")).toBeInTheDocument();
    expect(within(none).getByText(/Only users without a plan/)).toBeInTheDocument();
  });

  it("does not warn when the gateway has no plan: every user can then be served by every key", () => {
    render(<MemoryRouter><TiersPanel creds={[cred("a", "pro"), cred("b", null)]} plans={[]} /></MemoryRouter>);
    expect(screen.getAllByText("No plan yet: every user can be served by these keys.")).toHaveLength(3);
    expect(screen.queryByText(/No plan can use these keys/)).toBeNull();
  });

  it("warns on a tier whose keys no one can use: plans exist, a default one among them, none picks the tier", () => {
    render(<MemoryRouter><TiersPanel creds={[cred("c", "pro")]} plans={[{ ...plan("starter", ["free"]), is_default: true } as Plan]} /></MemoryRouter>);
    const pro = screen.getByRole("region", { name: "Tier Pro tier" });
    expect(within(pro).getByText("No plan can use these keys yet. Tick this tier on a plan.")).toBeInTheDocument();
  });
});
