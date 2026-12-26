import { describe, it, expect } from "vitest";
import { fillParams, paramLabel } from "./Providers";

describe("provider address with an account", () => {
  it("fills the account into the address and names it plainly", () => {
    const base = "https://api.cloudflare.com/client/v4/accounts/{account_id}/ai/v1";
    expect(fillParams(base, { account_id: "abc123" })).toBe("https://api.cloudflare.com/client/v4/accounts/abc123/ai/v1");
    expect(fillParams(base, {})).toBe(base);
    expect(fillParams(base, { account_id: "a/b" })).toBe("https://api.cloudflare.com/client/v4/accounts/a%2Fb/ai/v1");
    expect(paramLabel("account_id")).toBe("Account ID");
  });
});
