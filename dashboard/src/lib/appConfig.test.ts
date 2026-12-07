import { describe, expect, it } from "vitest";
import { hexToHslVar, mergeConfig } from "./appConfig";

describe("runtime config", () => {
  it("fills what the file leaves out and ignores a half-set identity provider", () => {
    const c = mergeConfig({ brand: { name: "Acme AI" }, auth: { oidc: { issuer: "https://id.acme.test", client_id: "" } } });
    expect(c.brand.name).toBe("Acme AI");
    expect(c.gateway_url).toBe("");
    expect(c.auth.admin_key).toBe(true);
    expect(c.auth.oidc).toBeUndefined();
  });
  it("keeps a complete identity provider", () => {
    const c = mergeConfig({ auth: { admin_key: false, oidc: { issuer: "https://id.acme.test", client_id: "dash" } } });
    expect(c.auth.admin_key).toBe(false);
    expect(c.auth.oidc?.client_id).toBe("dash");
  });
  it("names nobody until the installation does", () => {
    const c = mergeConfig({});
    expect(c.brand.name).toBe("Gateway");
    expect(c.brand.tagline).toBe("Administration");
    expect(mergeConfig({ brand: { name: "Acme AI", tagline: "Console" } }).brand.tagline).toBe("Console");
  });
  it("survives a broken file", () => {
    expect(mergeConfig("nonsense").brand.name).toBe("Gateway");
    expect(mergeConfig(null).auth.admin_key).toBe(true);
  });
  it("turns a hex colour into the theme's HSL form", () => {
    expect(hexToHslVar("#22c55e")).toBe("142 71% 45%");
    expect(hexToHslVar("#000000")).toBe("0 0% 0%");
    expect(hexToHslVar("green")).toBeNull();
  });
});
