import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, fireEvent, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import Setup from "./Setup";
import { SetupGate } from "@/components/admin/SetupGate";

let setupState: { finished: boolean; skipped: boolean; has_account: boolean; database: { driver: string } } | undefined;
const created: unknown[] = [];
const finished: boolean[] = [];
let createError: Error | null = null;

vi.mock("@/lib/api/setup", () => ({
  MIN_PASSWORD: 12,
  useSetupState: () => ({ isLoading: false, data: setupState }),
  useCreateAccount: () => ({
    isPending: false,
    mutateAsync: async (b: unknown) => {
      if (createError) throw createError;
      created.push(b);
      return { username: "paul" };
    },
  }),
  useFinishSetup: () => ({ isPending: false, mutateAsync: async (s: boolean) => { finished.push(s); } }),
}));
vi.mock("@/lib/api/config", () => ({
  useModels: () => ({ data: { rows: [] } }),
  useProviders: () => ({ data: { rows: [{ slug: "ollama", name: "Ollama", archived_at: null, credential_count: 1 }] } }),
  useCreateProvider: () => ({ isPending: false, mutateAsync: async () => ({}) }),
  useCreateCredential: () => ({ isPending: false, mutateAsync: async () => ({}) }),
}));
vi.mock("@/components/admin/ProviderCatalogPicker", () => ({
  ProviderCatalogPicker: () => <div>catalogue</div>,
  host: (u: string) => u,
}));
vi.mock("@/components/admin/UpstreamModelsPanel", () => ({ UpstreamModelsPanel: ({ slug }: { slug: string }) => <div>models of {slug}</div> }));

function at(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/setup" element={<Setup />} />
        <Route path="/" element={<SetupGate><div>dashboard home</div></SetupGate>} />
      </Routes>
    </MemoryRouter>,
  );
}

describe("setup", () => {
  beforeEach(() => {
    setupState = { finished: false, skipped: false, has_account: false, database: { driver: "sqlite" } };
    created.length = 0;
    finished.length = 0;
    createError = null;
  });

  it("opens before the dashboard until it is finished", () => {
    at("/");
    expect(screen.getByText("Create your account")).toBeTruthy();
    setupState = { ...setupState!, finished: true };
    at("/");
    expect(screen.getByText("dashboard home")).toBeTruthy();
  });

  it("checks the account before sending it", async () => {
    at("/setup");
    fireEvent.change(screen.getByLabelText("Username"), { target: { value: "x" } });
    fireEvent.click(screen.getByText("Create the account"));
    expect(screen.getByRole("alert").textContent).toContain("3 to 64");
    fireEvent.change(screen.getByLabelText("Username"), { target: { value: "Paul" } });
    fireEvent.change(screen.getByLabelText("Password"), { target: { value: "short" } });
    fireEvent.click(screen.getByText("Create the account"));
    expect(screen.getByRole("alert").textContent).toContain("12 characters");
    fireEvent.change(screen.getByLabelText("Password"), { target: { value: "a long enough password" } });
    fireEvent.change(screen.getByLabelText("Confirm the password"), { target: { value: "a long enough passworD" } });
    fireEvent.click(screen.getByText("Create the account"));
    expect(screen.getByRole("alert").textContent).toContain("differ");
    expect(created).toHaveLength(0);
    fireEvent.change(screen.getByLabelText("Confirm the password"), { target: { value: "a long enough password" } });
    fireEvent.click(screen.getByText("Create the account"));
    await waitFor(() => expect(created).toEqual([{ username: "paul", password: "a long enough password" }]));
    expect(await screen.findByText("Pick a provider")).toBeTruthy();
  });

  it("shows the gateway's refusal", async () => {
    createError = new Error("an account already exists: sign in with it");
    at("/setup");
    fireEvent.change(screen.getByLabelText("Username"), { target: { value: "paul" } });
    fireEvent.change(screen.getByLabelText("Password"), { target: { value: "a long enough password" } });
    fireEvent.change(screen.getByLabelText("Confirm the password"), { target: { value: "a long enough password" } });
    fireEvent.click(screen.getByText("Create the account"));
    expect((await screen.findByRole("alert")).textContent).toContain("already exists");
  });

  it("goes on with a provider already connected", async () => {
    setupState = { ...setupState!, has_account: true };
    at("/setup");
    fireEvent.click(screen.getByText("Continue"));
    expect(screen.getByText("Already connected")).toBeTruthy();
    fireEvent.click(screen.getByText("Pick its models"));
    expect(screen.getByText("models of ollama")).toBeTruthy();
  });

  it("can be skipped at once, and says so to the gateway", async () => {
    at("/setup");
    fireEvent.click(screen.getByText("Skip setup"));
    await waitFor(() => expect(finished).toEqual([true]));
  });

  it("is finished, not skipped, from its last step", async () => {
    setupState = { ...setupState!, has_account: true };
    at("/setup");
    fireEvent.click(screen.getByText("Continue"));
    fireEvent.click(screen.getByText("Skip this step"));
    fireEvent.click(await screen.findByText("Open the dashboard"));
    await waitFor(() => expect(finished).toEqual([false]));
  });
});
