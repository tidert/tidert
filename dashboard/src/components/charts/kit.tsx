import type { ReactNode } from "react";
import type { TooltipProps } from "recharts";
import { cn } from "@/lib/utils";

export const SERIES = [1, 2, 3, 4, 5, 6].map((n) => `hsl(var(--series-${n}))`);
export const OTHER = "hsl(var(--series-other))";
export const PREVIOUS = "hsl(var(--muted-foreground))";

export function seriesColors(keys: string[], otherKey = "other"): Map<string, string> {
  const out = new Map<string, string>();
  let i = 0;
  for (const k of keys) {
    if (out.has(k)) continue;
    if (k === otherKey || i >= SERIES.length) out.set(k, OTHER);
    else out.set(k, SERIES[i++]);
  }
  return out;
}

const tick = { fontSize: 11, fill: "hsl(var(--muted-foreground))" };

export const xAxis = { tick, tickLine: false, axisLine: false, tickMargin: 8, minTickGap: 16 } as const;
export const yAxis = { tick, tickLine: false, axisLine: false, tickMargin: 4, width: 48, tickCount: 4 } as const;
export const grid = { vertical: false, stroke: "hsl(var(--border))", strokeOpacity: 0.7 } as const;
export const gridX = { horizontal: false, stroke: "hsl(var(--border))", strokeOpacity: 0.7 } as const;
export const lineCursor = { stroke: "hsl(var(--muted-foreground))", strokeOpacity: 0.35, strokeWidth: 1 } as const;
export const bandCursor = { fill: "hsl(var(--muted))", fillOpacity: 0.6 } as const;
export const margin = { top: 8, right: 8, bottom: 0, left: 0 } as const;

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

export function dayLabel(iso: string): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(iso);
  return m ? `${MONTHS[Number(m[2]) - 1]} ${Number(m[3])}` : iso;
}

export function monthLabel(iso: string): string {
  const m = /^(\d{4})-(\d{2})/.exec(iso);
  return m ? `${MONTHS[Number(m[2]) - 1]} ${m[1].slice(2)}` : iso;
}

export function labelWidth(labels: string[], max = 160, min = 56): number {
  const longest = labels.reduce((n, l) => Math.max(n, l.length), 0);
  return Math.min(max, Math.max(min, Math.round(longest * 6.4) + 8));
}

export function Swatch({ color, dashed }: { color: string; dashed?: boolean }) {
  return dashed ? (
    <i aria-hidden className="inline-block w-3 border-t-[1.5px] border-dashed" style={{ borderColor: color }} />
  ) : (
    <i aria-hidden className="inline-block h-2 w-2 shrink-0 rounded-[3px]" style={{ background: color }} />
  );
}

export function Legend({ items, className }: { items: { key: string; label: ReactNode; color: string; dashed?: boolean }[]; className?: string }) {
  if (items.length < 2) return null;
  return (
    <div className={cn("flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground", className)}>
      {items.map((it) => (
        <span key={it.key} className="inline-flex min-w-0 items-center gap-1.5">
          <Swatch color={it.color} dashed={it.dashed} />
          <span className="truncate">{it.label}</span>
        </span>
      ))}
    </div>
  );
}

type TipRow = { key: string; label: ReactNode; value: ReactNode; color?: string; dashed?: boolean };

export function TipCard({ title, rows, footer }: { title?: ReactNode; rows: TipRow[]; footer?: TipRow }) {
  return (
    <div className="min-w-[160px] rounded-lg border border-border bg-popover/95 px-3 py-2 text-xs shadow-lg backdrop-blur-sm">
      {title != null && <div className="mb-1.5 font-medium text-foreground">{title}</div>}
      <div className="space-y-1">
        {rows.map((r) => (
          <div key={r.key} className="flex items-center justify-between gap-6">
            <span className="flex min-w-0 items-center gap-1.5 text-muted-foreground">
              {r.color && <Swatch color={r.color} dashed={r.dashed} />}
              <span className="truncate">{r.label}</span>
            </span>
            <span className="tabular-nums font-medium text-foreground">{r.value}</span>
          </div>
        ))}
      </div>
      {footer && (
        <div className="mt-1.5 flex items-center justify-between gap-6 border-t border-border pt-1.5">
          <span className="text-muted-foreground">{footer.label}</span>
          <span className="tabular-nums font-medium text-foreground">{footer.value}</span>
        </div>
      )}
    </div>
  );
}

export function makeTip(opts: {
  title?: (label: string, payload: Record<string, unknown> | undefined) => ReactNode;
  value: (v: number, key: string) => ReactNode;
  name?: (key: string) => ReactNode;
  dashed?: (key: string) => boolean;
  total?: (v: number) => ReactNode;
  hide?: (key: string, row: Record<string, unknown>) => boolean;
}) {
  return function Tip({ active, payload, label }: TooltipProps<number, string>) {
    if (!active || !payload?.length) return null;
    const rows = payload
      .filter((p) => p.value != null && !(opts.hide?.(String(p.dataKey), (p.payload ?? {}) as Record<string, unknown>) ?? false))
      .map((p) => {
        const key = String(p.dataKey);
        return { key, label: opts.name ? opts.name(key) : (p.name ?? key), value: opts.value(Number(p.value), key), color: (p.color ?? p.stroke ?? p.fill) as string | undefined, dashed: opts.dashed?.(key) };
      });
    if (!rows.length) return null;
    const sum = rows.reduce((n, r) => n + (Number(payload.find((p) => String(p.dataKey) === r.key)?.value) || 0), 0);
    return (
      <TipCard
        title={opts.title ? opts.title(String(label ?? ""), payload[0]?.payload as Record<string, unknown> | undefined) : label}
        rows={rows}
        footer={opts.total && rows.length > 1 ? { key: "total", label: "Total", value: opts.total(sum) } : undefined}
      />
    );
  };
}

export function AreaFill({ id, color }: { id: string; color: string }) {
  return (
    <defs>
      <linearGradient id={id} x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stopColor={color} stopOpacity={0.22} />
        <stop offset="100%" stopColor={color} stopOpacity={0} />
      </linearGradient>
    </defs>
  );
}

const trim = (s: string) => (s.includes(".") ? s.replace(/0+$/, "").replace(/\.$/, "") : s);

export function usdTick(v: number): string {
  const a = Math.abs(v);
  const sign = v < 0 ? "-" : "";
  if (a === 0) return "$0";
  if (a >= 1e6) return `${sign}$${trim((a / 1e6).toFixed(1))}M`;
  if (a >= 1e3) return `${sign}$${trim((a / 1e3).toFixed(1))}k`;
  if (a >= 1) return `${sign}$${trim(a.toFixed(2))}`;
  if (a >= 0.01) return `${sign}$${trim(a.toFixed(3))}`;
  return `${sign}$${trim(a.toPrecision(2))}`;
}
