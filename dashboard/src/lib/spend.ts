import type { UsageTimelinePoint } from "@/lib/api/types";

export function usd(v: number): string {
  if (v >= 100) return `$${v.toFixed(0)}`;
  if (v >= 1) return `$${v.toFixed(2)}`;
  return `$${v.toFixed(4)}`;
}

export function count(v: number): string {
  if (v >= 1_000_000) return `${(v / 1_000_000).toFixed(1)}M`;
  if (v >= 10_000) return `${(v / 1000).toFixed(0)}k`;
  if (v >= 1000) return `${(v / 1000).toFixed(1)}k`;
  return String(Math.round(v));
}

function dayKey(d: Date): string {
  return d.toISOString().slice(0, 10);
}

export function splitPeriods(series: UsageTimelinePoint[], days: number, today = new Date()) {
  const byDay = new Map(series.map((p) => [p.date.slice(0, 10), p.value]));
  const rows: { date: string; current: number; previous: number }[] = [];
  let current = 0;
  let previous = 0;
  for (let i = days - 1; i >= 0; i--) {
    const d = new Date(today);
    d.setUTCDate(d.getUTCDate() - i);
    const p = new Date(d);
    p.setUTCDate(p.getUTCDate() - days);
    const cur = byDay.get(dayKey(d)) ?? 0;
    const prev = byDay.get(dayKey(p)) ?? 0;
    current += cur;
    previous += prev;
    rows.push({ date: dayKey(d), current: cur, previous: prev });
  }
  return { rows, current, previous };
}

export function change(current: number, previous: number): string {
  if (previous === 0) return current === 0 ? "no change" : "new this period";
  const pct = ((current - previous) / previous) * 100;
  return `${pct >= 0 ? "+" : ""}${pct.toFixed(0)}% vs previous ${pct >= 0 ? "↑" : "↓"}`;
}
