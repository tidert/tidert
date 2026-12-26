import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { TiersPanel } from "./TiersPanel";

const { patched } = vi.hoisted(() => ({ patched: [] as Record<string, unknown>[] }));
const pro = {
  slug: "pro", name: "Pro", description: "", display_order: 1, fails_before_block: 3, default_cooldown_s: 30, max_attempts: 3,
  auto_race: false, first_token_timeout_ms: 30000, response_timeout_ms: 300000, race_after_ms: 0, max_inflight: 0,
  auth_block_s: 300, out_of_credit_block_s: 3600,
};

vi.mock("@/lib/api/categories", async (orig) => ({
  ...(await orig<typeof import("@/lib/api/categories")>()),
  useCredentialCategories: () => ({ isLoading: false, error: null, data: { rows: [pro] } }),
  useCreateCredentialCategory: () => ({ mutateAsync: async () => ({}) }),
  usePatchCredentialCategory: () => ({ mutateAsync: async (b: Record<string, unknown>) => { patched.push(b); } }),
  useDeleteCredentialCategory: () => ({ mutateAsync: async () => ({}) }),
}));

describe("Tiers", () => {
  it("shows and edits every routing setting of a tier, the block times included", async () => {
    render(<MemoryRouter><TiersPanel creds={[]} plans={[]} /></MemoryRouter>);
    const tier = screen.getByRole("region", { name: "Tier Pro" });
    expect(within(tier).getByText("Refused key set aside for").parentElement).toHaveTextContent("5 min");
    expect(within(tier).getByText("Key out of credit set aside for").parentElement).toHaveTextContent("1 h");
    fireEvent.click(screen.getByRole("button", { name: "Edit tier Pro" }));
    const dialog = screen.getByRole("dialog");
    const set = (label: string, v: string) => fireEvent.change(within(dialog).getByText(label).parentElement!.querySelector("input")!, { target: { value: v } });
    set("First word within (s)", "8");
    set("Longest answer (s)", "60");
    fireEvent.click(screen.getByRole("switch"));
    set("Start it after (s)", "1.5");
    set("Calls at once per key", "40");
    set("Refused key set aside for (s)", "120");
    set("Key out of credit set aside for (s)", "900");
    fireEvent.click(screen.getByRole("button", { name: /Save/ }));
    await waitFor(() => expect(patched).toHaveLength(1));
    expect(patched[0]).toMatchObject({
      slug: "pro", auto_race: true, first_token_timeout_ms: 8000, response_timeout_ms: 60000,
      race_after_ms: 1500, max_inflight: 40, auth_block_s: 120, out_of_credit_block_s: 900,
    });
  });
});
