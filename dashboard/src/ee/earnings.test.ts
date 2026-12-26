import { describe, expect, it } from "vitest";
import { earnings } from "./components/earnings";
import { usd } from "@/lib/traces/format";

describe("what was earned", () => {
  it("shows a call's margin, its percentage, the price billed and where the cost came from", () => {
    expect(earnings.callCells({ "gateway.cost.usd": 0.005, "gateway.cost.upstream_usd": 0.004, "gateway.cost.margin_usd": 0.001, "gateway.cost.markup_percent": 25, "gateway.cost.source": "provider" })).toEqual([
      ["Margin +25%", "+$0.001"],
      ["Billed", "$0.005"],
      ["Cost from", "the provider's bill"],
    ]);
  });

  it("shows a discount as a negative margin", () => {
    const cells = earnings.callCells({ "gateway.cost.usd": 0.003, "gateway.cost.margin_usd": -0.001, "gateway.cost.markup_percent": -25, "gateway.cost.source": "price_list" });
    expect(cells[0]).toEqual(["Margin -25%", "-$0.001"]);
    expect(cells[2]).toEqual(["Cost from", "the price list"]);
  });

  it("adds nothing to a call recorded before margins were kept", () => {
    expect(earnings.callCells({ "gateway.cost.usd": 0.005, "gateway.cost.upstream_usd": 0.005 })).toEqual([]);
  });

  it("labels what a row earned, and nothing for a row without a cost", () => {
    expect(earnings.rowLabel({ cost_usd: 0.015, upstream_cost_usd: 0.012, margin_usd: 0.003 })).toBe("+$0.003");
    expect(earnings.rowLabel({ cost_usd: 0 })).toBeNull();
    expect(earnings.rowLabel({ cost_usd: 0.000128, upstream_cost_usd: 0.000102, margin_usd: 0.000026 }, (v) => `$${v.toFixed(6)}`)).toBe("+$0.000026");
    expect(earnings.rowLabel({ cost_usd: 0, upstream_cost_usd: 0, margin_usd: 0 })).toBeNull();
    expect(earnings.rowLabel({ cost_usd: 0.01, upstream_cost_usd: 0.01, margin_usd: 0 })).toBe("+$0");
  });

  it("never shows a tiny amount as zero, and tells two small amounts apart", () => {
    expect(usd(0.000018)).toBe("$0.000018");
    expect(usd(0)).toBe("$0");
    expect(usd(0.0042)).toBe("$0.0042");
    expect(usd(0.000102)).toBe("$0.000102");
    expect(usd(0.0001275)).not.toBe(usd(0.000102));
    expect(usd(0.026186)).toBe("$0.026");
  });
});
