import type { EarningsExtension } from "@/lib/extensions";
import { usd } from "@/lib/traces/format";

const signed = (v: number, format = usd) => (v < 0 ? `-${format(-v)}` : `+${format(v)}`);

export const earnings: EarningsExtension = {
  callCells: (a) => {
    const margin = a["gateway.cost.margin_usd"];
    const billed = a["gateway.cost.usd"];
    if (typeof margin !== "number" || typeof billed !== "number") return [];
    const pct = typeof a["gateway.cost.markup_percent"] === "number" ? a["gateway.cost.markup_percent"] : 0;
    const source = a["gateway.cost.source"];
    return [
      [`Margin ${pct > 0 ? "+" : ""}${pct}%`, signed(margin)],
      ["Billed", usd(billed)],
      ["Cost from", source === "provider" ? "the provider's bill" : source === "price_list" ? "the price list" : "—"],
    ];
  },
  rowLabel: (row, format) => (row.margin_usd == null || (row.margin_usd === 0 && !row.upstream_cost_usd) ? null : signed(row.margin_usd, format)),
  exportColumns: [{ key: "margin_usd", label: "margin_usd" }],
};
