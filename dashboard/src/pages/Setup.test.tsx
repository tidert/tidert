import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, fireEvent, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import Setup from "./Setup";
import { SetupGate } from "@/components/admin/SetupGate";

let setupState:
  | {
      finished: boolean;
      skipped: boolean;
      has_account: boolean;
      database: { driver: string; editable?: boolean };
    }
  | undefined;
const chosen: unknown[] = [];
const keys: unknown[][] = [];
let currentKey = "";
let waited = 0;
const created: unknown[] = [];
const finished: boolean[] = [];
let createError: Error | null = null;
let modelRows: { alias: string }[] = [];
const keysMade: unknown[] = [];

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
  useChooseDatabase: () => ({
    isPending: false,
    mutateAsync: async (b: { driver: string; url?: string }) => {
      if (b.url?.includes("wrong"))
        throw new Error("Postgres did not accept the connection");
      chosen.push(b);
      return { driver: b.driver, restart: true };
    },
  }),
  waitForGateway: async () => {
    waited++;
  },
  useFinishSetup: () => ({
    isPending: false,
    mutateAsync: async (s: boolean) => {
      finished.push(s);
    },
  }),
}));
vi.mock("@/lib/api/config", () => ({
  useModels: () => ({ data: { rows: modelRows } }),
  useProviders: () => ({
    data: {
      rows: [
        {
          slug: "ollama",
          name: "Ollama",
          archived_at: null,
          credential_count: 1,
        },
      ],
    },
  }),
  useCreateProvider: () => ({
    isPending: false,
    mutateAsync: async () => ({}),
  }),
  useCreateCredential: () => ({
    isPending: false,
    mutateAsync: async (b: { raw_value: string }) => {
      keys.push(["create", b.raw_value]);
      return { id: "cred-1" };
    },
  }),
  useRotateCredential: () => ({
    isPending: false,
    mutateAsync: async (b: { id: string; raw_value: string }) => {
      keys.push(["rotate", b.id, b.raw_value]);
    },
  }),
  usePatchCredential: () => ({
    isPending: false,
    mutateAsync: async (b: { id: string; status: string }) => {
      keys.push([b.status, b.id]);
    },
  }),
}));
vi.mock("@/lib/api/apiKeys", () => ({
  useCreateApiKey: () => ({
    isPending: false,
    mutateAsync: async (b: unknown) => {
      keysMade.push(b);
      return { id: "k1", token: "sk-tide-first" };
    },
  }),
}));
vi.mock("@/lib/api/client", () => ({
  getApiBaseUrl: () => "http://127.0.0.1:8002",
  api: async () => ({
    provider_slug: "openai",
    rows: [],
    reason: currentKey === "good" ? undefined : "upstream_auth_failed_401",
  }),
}));
vi.mock("@/components/admin/ProviderCatalogPicker", () => ({
  ProviderCatalogPicker: ({ onPick }: { onPick: (p: unknown) => void }) => (
    <button
      onClick={() =>
        onPick({
          slug: "openai",
          name: "OpenAI",
          group: "lab",
          compat: "openai",
          base_url: "https://api.openai.com/v1",
          env_var: "OPENAI_API_KEY",
          keys_url: "",
          docs_url: "",
          auth: "api_key",
          added: false,
        })
      }
    >
      catalogue
    </button>
  ),
  host: (u: string) => u,
}));
vi.mock("@/components/admin/UpstreamModelsPanel", () => ({
  UpstreamModelsPanel: ({ slug }: { slug: string }) => (
    <div>models of {slug}</div>
  ),
}));

function at(path: string) {
  return render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path="/setup" element={<Setup />} />
          <Route
            path="/"
            element={
              <SetupGate>
                <div>dashboard home</div>
              </SetupGate>
            }
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("setup", () => {
  beforeEach(() => {
    setupState = {
      finished: false,
      skipped: false,
      has_account: false,
      database: { driver: "sqlite" },
    };
    created.length = 0;
    finished.length = 0;
    createError = null;
    chosen.length = 0;
    keys.length = 0;
    waited = 0;
    modelRows = [];
    keysMade.length = 0;
  });

  it("names the account admin unless it is changed", async () => {
    at("/setup");
    expect((screen.getByLabelText("Username") as HTMLInputElement).value).toBe("admin");
    fireEvent.change(screen.getByLabelText("Password"), { target: { value: "a long enough password" } });
    fireEvent.change(screen.getByLabelText("Confirm the password"), { target: { value: "a long enough password" } });
    fireEvent.click(screen.getByText("Create the account"));
    await waitFor(() => expect(created).toEqual([{ username: "admin", password: "a long enough password" }]));
  });

  it("ends on a key and the command of a first call to its first model", async () => {
    setupState = { ...setupState!, has_account: true };
    modelRows = [{ alias: "qwen2.5:7b" }];
    at("/setup");
    fireEvent.click(screen.getByText("Continue"));
    fireEvent.click(screen.getByText("Skip this step"));
    fireEvent.click(await screen.findByText("Create an API key"));
    const code = await screen.findByText(/v1\/chat\/completions/);
    expect(keysMade).toHaveLength(1);
    expect(code.textContent).toContain("curl http://127.0.0.1:8002/v1/chat/completions");
    expect(code.textContent).toContain('-H "Authorization: Bearer sk-tide-first"');
    expect(code.textContent).toContain('"model": "qwen2.5:7b"');
  });

  it("offers no call before a model is added", async () => {
    setupState = { ...setupState!, has_account: true };
    at("/setup");
    fireEvent.click(screen.getByText("Continue"));
    fireEvent.click(screen.getByText("Skip this step"));
    expect(await screen.findByText("Open the dashboard")).toBeTruthy();
    expect(screen.queryByText("Create an API key")).toBeNull();
  });

  it("asks for the database first only when tide dev can change it", async () => {
    at("/setup");
    expect(screen.queryByText("Pick its database")).toBeNull();
    setupState = {
      ...setupState!,
      database: { driver: "sqlite", editable: true },
    };
    at("/setup");
    expect(screen.getByText("Pick its database")).toBeTruthy();
    fireEvent.click(screen.getByRole("radio", { name: /Postgres/ }));
    fireEvent.change(screen.getByLabelText("Postgres address"), {
      target: { value: "mysql://x" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Continue/ }));
    expect(screen.getByRole("alert").textContent).toContain("Postgres address");
    fireEvent.change(screen.getByLabelText("Postgres address"), {
      target: { value: "postgres://u:wrong@h/db" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Continue/ }));
    expect((await screen.findByRole("alert")).textContent).toContain(
      "did not accept",
    );
    expect(chosen).toHaveLength(0);
    fireEvent.change(screen.getByLabelText("Postgres address"), {
      target: { value: "postgres://u:p@h/db" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Continue/ }));
    expect(await screen.findByText("Create your account")).toBeTruthy();
    expect(chosen).toEqual([
      { driver: "postgres", url: "postgres://u:p@h/db" },
    ]);
    expect(waited).toBe(1);
  });

  it("keeps SQLite without restarting the gateway", async () => {
    setupState = {
      ...setupState!,
      database: { driver: "sqlite", editable: true },
    };
    at("/setup");
    fireEvent.click(screen.getByRole("button", { name: /Continue/ }));
    expect(await screen.findByText("Create your account")).toBeTruthy();
    expect(chosen).toHaveLength(0);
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
    fireEvent.change(screen.getByLabelText("Username"), {
      target: { value: "x" },
    });
    fireEvent.click(screen.getByText("Create the account"));
    expect(screen.getByRole("alert").textContent).toContain("3 to 64");
    fireEvent.change(screen.getByLabelText("Username"), {
      target: { value: "Paul" },
    });
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "short" },
    });
    fireEvent.click(screen.getByText("Create the account"));
    expect(screen.getByRole("alert").textContent).toContain("12 characters");
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "a long enough password" },
    });
    fireEvent.change(screen.getByLabelText("Confirm the password"), {
      target: { value: "a long enough passworD" },
    });
    fireEvent.click(screen.getByText("Create the account"));
    expect(screen.getByRole("alert").textContent).toContain("differ");
    expect(created).toHaveLength(0);
    fireEvent.change(screen.getByLabelText("Confirm the password"), {
      target: { value: "a long enough password" },
    });
    fireEvent.click(screen.getByText("Create the account"));
    await waitFor(() =>
      expect(created).toEqual([
        { username: "paul", password: "a long enough password" },
      ]),
    );
    expect(await screen.findByText("Pick a provider")).toBeTruthy();
  });

  it("shows the gateway's refusal", async () => {
    createError = new Error("an account already exists: sign in with it");
    at("/setup");
    fireEvent.change(screen.getByLabelText("Username"), {
      target: { value: "paul" },
    });
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "a long enough password" },
    });
    fireEvent.change(screen.getByLabelText("Confirm the password"), {
      target: { value: "a long enough password" },
    });
    fireEvent.click(screen.getByText("Create the account"));
    expect((await screen.findByRole("alert")).textContent).toContain(
      "already exists",
    );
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

  it("keeps you on the key when the provider refuses it, and replaces it when pasted again", async () => {
    setupState = { ...setupState!, has_account: true };
    at("/setup");
    fireEvent.click(screen.getByText("Continue"));
    fireEvent.click(screen.getByText("catalogue"));
    currentKey = "bad";
    fireEvent.change(screen.getByLabelText("API key"), {
      target: { value: "bad" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Add OpenAI/ }));
    expect((await screen.findByRole("alert")).textContent).toContain(
      "OpenAI refused this key (401)",
    );
    expect(keys).toEqual([
      ["create", "bad"],
      ["disabled", "cred-1"],
    ]);
    currentKey = "good";
    fireEvent.change(screen.getByLabelText("API key"), {
      target: { value: "good" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Add OpenAI/ }));
    expect(await screen.findByText("models of openai")).toBeTruthy();
    expect(keys.slice(2)).toEqual([
      ["rotate", "cred-1", "good"],
      ["active", "cred-1"],
    ]);
  });
});
