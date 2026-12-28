import { describe, expect, it } from "vitest";
import { counterValue, unitPrice, usd } from "./spend";

describe("unitPrice", () => {
  it("never shows a price as zero, nor rounds it away", () => {
    expect(unitPrice(0.000018)).toBe("$0.000018/1k");
    expect(unitPrice(0.00006)).toBe("$0.00006/1k");
    expect(unitPrice(0.00018)).toBe("$0.00018/1k");
    expect(unitPrice(0.0025)).toBe("$0.0025/1k");
    expect(unitPrice(0.015)).toBe("$0.015/1k");
    expect(unitPrice(0.0123456)).toBe("$0.0123/1k");
  });

  it("shows no price as a dash", () => {
    expect(unitPrice(0)).toBe("—");
  });
});

describe("counterValue", () => {
  it("shows a dollar counter as an amount, not as the float the gateway sums", () => {
    expect(counterValue("cost_usd", 3.8788768150000017)).toBe("$3.878877");
    expect(counterValue("cost_usd", 12)).toBe("$12.00");
  });

  it("shows a count as a whole number with separators", () => {
    expect(counterValue("tokens_total", 1234567)).toBe("1,234,567");
    expect(counterValue("requests", 1238)).toBe("1,238");
  });
});

describe("usd", () => {
  it("writes zero as $0.00, not $0.0000", () => {
    expect(usd(0)).toBe("$0.00");
    expect(usd(0.5)).toBe("$0.5000");
    expect(usd(12.3)).toBe("$12.30");
  });
});
