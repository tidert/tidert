import { describe, expect, it } from "vitest";
import { unitPrice } from "./spend";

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
