import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { TokenGate } from "./TokenGate";
import { GatewayApiError } from "@/lib/api/client";

const apiMock = vi.fn();
vi.mock("@/lib/api/client", async () => {
  const actual = await vi.importActual<typeof import("@/lib/api/client")>("@/lib/api/client");
  return { ...actual, api: (...a: unknown[]) => apiMock(...a) };
});

afterEach(() => {
  sessionStorage.clear();
  apiMock.mockReset();
});

function signInWith(key: string) {
  fireEvent.change(screen.getByLabelText("Admin key"), { target: { value: key } });
  fireEvent.click(screen.getByRole("button", { name: /admin key/i }));
}

vi.mock("@/lib/appConfig", async () => {
  const actual = await vi.importActual<typeof import("@/lib/appConfig")>("@/lib/appConfig");
  return { ...actual, appConfig: () => actual.mergeConfig({ brand: { name: "Acme AI", tagline: "Console des modèles" } }) };
});

describe("sign-in", () => {
  it("shows the installation's brand and no product name", () => {
    render(<TokenGate><div>the admin</div></TokenGate>);
    expect(screen.getByText("Acme AI")).toBeTruthy();
    expect(screen.getByText("Console des modèles")).toBeTruthy();
    expect(document.body.textContent).not.toMatch(/fluxrt/i);
    expect(screen.getByLabelText("Admin key").getAttribute("placeholder")).not.toMatch(/fluxrt/i);
  });

  it("lets an administrator in, and asks the gateway rather than reading the token", async () => {
    apiMock.mockResolvedValue({});
    render(<TokenGate><div>the admin</div></TokenGate>);
    signInWith("op-key-0123456789abcdef0123456789");
    await waitFor(() => expect(screen.getByText("the admin")).toBeTruthy());
    expect(apiMock).toHaveBeenCalledWith("/admin/settings/runtime");
  });

  it("keeps out a signed-in user who does not administer the gateway", async () => {
    apiMock.mockRejectedValue(new GatewayApiError(403, null, "forbidden"));
    render(<TokenGate><div>the admin</div></TokenGate>);
    signInWith("a-user-token");
    await waitFor(() => expect(screen.getByText(/does not administer the gateway/)).toBeTruthy());
    expect(screen.queryByText("the admin")).toBeNull();
    expect(sessionStorage.getItem("gateway_token")).toBeNull();
  });

  it("says so when the credential is refused", async () => {
    apiMock.mockRejectedValue(new GatewayApiError(401, null, "unauthorized"));
    render(<TokenGate><div>the admin</div></TokenGate>);
    signInWith("wrong");
    await waitFor(() => expect(screen.getByText(/refused or has expired/)).toBeTruthy());
  });
});
