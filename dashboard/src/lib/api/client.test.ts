import { describe, it, expect, beforeEach, vi, afterEach } from "vitest";
import { api, setApiToken, GatewayApiError } from "./client";

const PRICING_REJECTION_BODY = {
  error: {
    message:
      "invalid_pricing: cost_per_1k_output_tokens=15 exceeds 1/1k ($1000/1M) — this is almost certainly a per-1M price entered into a per-1k field",
    type: "invalid_pricing",
    code: "invalid_pricing",
  },
  detail:
    "invalid_pricing: cost_per_1k_output_tokens=15 exceeds 1/1k ($1000/1M) — this is almost certainly a per-1M price entered into a per-1k field",
};

describe("api() error surfacing", () => {
  beforeEach(() => {
    setApiToken("test-token");
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    setApiToken(null);
  });

  it("surfaces the backend's string detail as the thrown message", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(JSON.stringify(PRICING_REJECTION_BODY), {
          status: 400,
        }),
      ),
    );

    await expect(api("/admin/models/some-alias", { method: "PATCH", body: {} }))
      .rejects.toMatchObject({
        message: expect.stringContaining(
          "exceeds 1/1k ($1000/1M) — this is almost certainly a per-1M price entered into a per-1k field",
        ),
      });
  });

  it("falls back to error.message when detail is a nested object", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(
          JSON.stringify({
            error: { message: "upstream unavailable", code: "unavailable" },
            detail: { code: "unavailable", reason: "upstream unavailable" },
          }),
          { status: 502 },
        ),
      ),
    );

    await expect(api("/v1/chat/completions", { method: "POST", body: {} }))
      .rejects.toMatchObject({ message: "upstream unavailable" });
  });

  it("still falls back to gateway_<status> when the body has no usable message", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(new Response("", { status: 500 })),
    );

    await expect(api("/admin/models")).rejects.toMatchObject({
      message: "gateway_500",
    });
  });

  it("still exposes the raw detail on GatewayApiError for callers that want it", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(JSON.stringify(PRICING_REJECTION_BODY), {
          status: 400,
        }),
      ),
    );

    try {
      await api("/admin/models/some-alias", { method: "PATCH", body: {} });
      expect.unreachable();
    } catch (exc) {
      expect(exc).toBeInstanceOf(GatewayApiError);
      expect((exc as GatewayApiError).detail).toBe(PRICING_REJECTION_BODY.detail);
    }
  });
});
