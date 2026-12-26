import { useMemo } from "react";
import { useSearchParams } from "react-router-dom";
import { ArrowLeftRight } from "lucide-react";
import { TableScroll } from "@/components/ui/table-scroll";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Button } from "@/components/ui/button";
import { SearchPicker } from "@/components/admin/SearchPicker";
import { ExportButton } from "@/components/admin/ExportButton";
import { Paged } from "@/components/admin/Paged";
import { useUsagePivot, useUsageByApp } from "@/lib/api/usage";
import { useUserDirectory } from "@/lib/api/auth";
import { useAdminApiKeys } from "@/lib/api/apiKeys";
import type { Span } from "@/lib/period";
import { cn } from "@/lib/utils";

export const PIVOT_OTHER = "__other__";

export const DIMS: { id: string; label: string }[] = [
  { id: "user_id", label: "User" },
  { id: "app_id", label: "App" },
  { id: "agent_id", label: "Agent" },
  { id: "end_user", label: "End user" },
  { id: "api_key_id", label: "API key" },
  { id: "model", label: "Model" },
  { id: "provider", label: "Provider" },
  { id: "served_by", label: "Served by" },
  { id: "kind", label: "Kind of call" },
  { id: "error_code", label: "Error" },
  { id: "client_version", label: "Version" },
  { id: "experiment", label: "Experiment" },
  { id: "variant", label: "Variant" },
  { id: "day", label: "Day" },
  { id: "hour", label: "Hour" },
  { id: "week", label: "Week" },
  { id: "month", label: "Month" },
];

export const VALUES: { id: string; label: string }[] = [
  { id: "requests", label: "Calls" },
  { id: "cost_usd", label: "Cost" },
  { id: "cost_per_request", label: "Cost per call" },
  { id: "tokens_total", label: "Tokens" },
  { id: "tokens_input", label: "Input tokens" },
  { id: "tokens_output", label: "Output tokens" },
  { id: "avg_latency_ms", label: "Average time" },
  { id: "errors", label: "Errors" },
  { id: "error_rate", label: "Error rate" },
  { id: "cache_hits", label: "Cache hits" },
  { id: "failovers", label: "Moved to another key" },
];

const PRESETS = [
  { label: "Cost by user and app", row: "user_id", col: "app_id", value: "cost_usd" },
  { label: "Calls per app and day", row: "app_id", col: "day", value: "requests" },
  { label: "Tokens by provider and model", row: "provider", col: "model", value: "tokens_total" },
  { label: "Errors by provider and day", row: "provider", col: "day", value: "error_rate" },
  { label: "Speed by model and provider", row: "model", col: "served_by", value: "avg_latency_ms" },
  { label: "Cost per call by API key", row: "api_key_id", col: "model", value: "cost_per_request" },
];

const dimLabel = (d: string) => DIMS.find((x) => x.id === d)?.label ?? d;
const valueLabel = (v: string) => VALUES.find((x) => x.id === v)?.label ?? v;

export function formatValue(unit: string | undefined, v: number | null | undefined): string {
  if (v == null) return "—";
  if (unit === "usd") {
    if (v === 0) return "$0";
    if (Math.abs(v) < 0.01) return `$${v.toLocaleString(undefined, { maximumSignificantDigits: 2, maximumFractionDigits: 10 })}`;
    return `$${v.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;
  }
  if (unit === "ms") return v >= 1000 ? `${(v / 1000).toFixed(v >= 10_000 ? 0 : 1)} s` : v < 1 ? "<1 ms" : `${Math.round(v)} ms`;
  if (unit === "ratio") return v > 0 && v < 0.0001 ? "<0.01%" : `${(v * 100).toFixed(v > 0 && v < 0.001 ? 2 : 1)}%`;
  if (v >= 1e9) return `${(v / 1e9).toFixed(1)}B`;
  if (v >= 1e6) return `${(v / 1e6).toFixed(1)}M`;
  if (v >= 1e4) return `${(v / 1e3).toFixed(1)}k`;
  return Math.round(v).toLocaleString();
}

export function formatTimeKey(dim: string, key: string): string {
  const d = new Date(key);
  if (Number.isNaN(d.getTime())) return key;
  const day = d.toLocaleDateString(undefined, { month: "short", day: "numeric", timeZone: "UTC" });
  if (dim === "hour") return `${day}, ${String(d.getUTCHours()).padStart(2, "0")}:00`;
  if (dim === "week") return `Week of ${day}`;
  if (dim === "month") return d.toLocaleDateString(undefined, { month: "short", year: "numeric", timeZone: "UTC" });
  return day;
}

const TIME = new Set(["day", "hour", "week", "month"]);

export function PivotPanel({ span, periodLabel }: { span: Span; periodLabel: string }) {
  const [params, setParams] = useSearchParams();
  const pick = (k: string, allowed: { id: string }[], d: string) => {
    const v = params.get(k) ?? "";
    return allowed.some((x) => x.id === v) ? v : d;
  };
  const row = pick("row", DIMS, "user_id");
  const colRaw = pick("col", DIMS, "app_id");
  const col = colRaw === row ? (row === "app_id" ? "user_id" : "app_id") : colRaw;
  const value = pick("value", VALUES, "cost_usd");
  const userId = params.get("user") ?? "";
  const appId = params.get("app") ?? "";
  const update = (patch: Record<string, string>) => {
    const next = new URLSearchParams(params);
    for (const [k, v] of Object.entries(patch)) {
      if (v) next.set(k, v);
      else next.delete(k);
    }
    setParams(next, { replace: true });
  };
  const setRow = (v: string) => update({ row: v });
  const setCol = (v: string) => update({ col: v });
  const setValue = (v: string) => update({ value: v });
  const setUserId = (v: string) => update({ user: v });
  const setAppId = (v: string) => update({ app: v });

  const userDir = useUserDirectory();
  const apps = useUsageByApp(365, 200);
  const keys = useAdminApiKeys({ include_revoked: true });
  const keyName = useMemo(() => new Map((keys.data ?? []).map((k) => [k.id, k.name || k.prefix])), [keys.data]);
  const userOptions = Array.from(userDir.data?.entries() ?? []).map(([id, u]) => ({ value: id, label: u.email || u.display_name || id }));
  const appOptions = (apps.data?.apps ?? []).map((a) => ({ value: a.app_id, label: a.app_id }));

  const q = useUsagePivot({ row, col, value, days: span, maxRows: 30, maxCols: 30, userId: userId || undefined, appId: appId || undefined, others: true });
  const data = q.data;

  const label = (dim: string, key: string, hidden = 0): string => {
    if (key === PIVOT_OTHER) return `Other (${hidden} more)`;
    if (key === "unknown") return "not set";
    if (TIME.has(dim)) return formatTimeKey(dim, key);
    if (dim === "user_id") return userDir.data?.get(key)?.email || userDir.data?.get(key)?.display_name || key;
    if (dim === "api_key_id") return keyName.get(key) ?? key;
    if (dim === "error_code" && key === "none") return "no error";
    return key;
  };

  const cellMap = useMemo(() => {
    const m = new Map<string, number>();
    for (const c of data?.cells ?? []) m.set(`${c.row}\x1f${c.col}`, c.value);
    return m;
  }, [data]);
  const maxCell = useMemo(() => Math.max(0, ...(data?.cells ?? []).filter((c) => c.row !== PIVOT_OTHER && c.col !== PIVOT_OTHER).map((c) => c.value)), [data]);
  const unit = data?.unit;
  const fmt = (v: number | null | undefined) => formatValue(unit, v);

  const exportRows = useMemo(() => {
    if (!data) return [];
    return data.row_keys.map((rk) => {
      const out: Record<string, string | number | null> = { [dimLabel(data.row)]: label(data.row, rk, data.hidden_rows ?? 0) };
      for (const ck of data.col_keys) out[label(data.col, ck, data.hidden_cols ?? 0)] = cellMap.get(`${rk}\x1f${ck}`) ?? null;
      out.Total = data.row_totals[rk] ?? null;
      return out;
    });
  }, [data, cellMap]);
  const exportCols = data ? [dimLabel(data.row), ...data.col_keys.map((ck) => label(data.col, ck, data.hidden_cols ?? 0)), "Total"].map((k) => ({ key: k, label: k })) : [];

  const swap = () => update({ row: col, col: row });

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap gap-2">
        {PRESETS.map((p) => {
          const on = row === p.row && col === p.col && value === p.value;
          return (
            <button
              key={p.label}
              type="button"
              aria-pressed={on}
              onClick={() => update({ row: p.row, col: p.col, value: p.value })}
              className={cn("rounded-full border px-3 py-1 text-xs transition-colors", on ? "border-foreground bg-accent text-foreground" : "border-border hover:bg-muted/40")}
            >
              {p.label}
            </button>
          );
        })}
      </div>

      <div className="grid grid-cols-2 items-end gap-3 md:grid-cols-[1fr_auto_1fr_1fr_1fr_1fr]">
        <Choice label="Rows" value={row} onChange={setRow} options={DIMS.filter((d) => d.id !== col)} />
        <Button type="button" variant="ghost" size="icon" className="hidden h-[34px] w-8 md:inline-flex" aria-label="Swap rows and columns" title="Swap rows and columns" onClick={swap}>
          <ArrowLeftRight className="h-4 w-4" />
        </Button>
        <Choice label="Columns" value={col} onChange={setCol} options={DIMS.filter((d) => d.id !== row)} />
        <Choice label="Value" value={value} onChange={setValue} options={VALUES} />
        <SearchPicker label="User" placeholder="Every user" options={userOptions} value={userId} onSelect={setUserId} />
        <SearchPicker label="App" placeholder="Every app" options={appOptions} value={appId} onSelect={setAppId} />
      </div>

      {q.isLoading ? (
        <div className="space-y-2">{Array.from({ length: 6 }).map((_, i) => <div key={i} className="h-8 animate-pulse rounded-md bg-muted/40" />)}</div>
      ) : q.error ? (
        <div className="rounded-md border border-destructive/40 bg-destructive/10 p-4 text-sm text-destructive">{(q.error as Error).message || "The pivot could not be computed."}</div>
      ) : !data || data.row_keys.length === 0 ? (
        <div className="rounded-xl border border-dashed border-border py-10 text-center text-sm text-muted-foreground">No call in {periodLabel.toLowerCase()}{userId || appId ? " for this filter" : ""}.</div>
      ) : (
        <>
          <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
            <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1">
              <span>
                <span className="text-muted-foreground">{valueLabel(data.value)}{data.ratio ? " over all calls" : " in total"}:</span>{" "}
                <span className="font-semibold tabular-nums">{fmt(data.grand_total)}</span>
              </span>
              {data.truncated && (
                <span className="text-xs text-muted-foreground">
                  {[
                    data.hidden_rows ? `${data.hidden_rows} more ${dimLabel(data.row).toLowerCase()} rows` : "",
                    data.hidden_cols ? `${data.hidden_cols} more ${dimLabel(data.col).toLowerCase()} columns` : "",
                  ].filter(Boolean).join(" and ")} gathered in Other
                </span>
              )}
            </div>
            <ExportButton rows={exportRows} columns={exportCols} filename={`pivot-${data.row}-${data.col}-${data.value}`} />
          </div>
          <div className="overflow-hidden rounded-xl border border-border bg-card">
            <Paged rows={data.row_keys}>{(pageRows) => (
              <TableScroll surface={false}>
                <table className="min-w-full text-sm">
                  <thead className="text-xs text-muted-foreground">
                    <tr className="border-b border-border">
                      <th className="sticky left-0 z-10 bg-card px-3 py-2 text-left font-normal">{dimLabel(data.row)} / {dimLabel(data.col)}</th>
                      {data.col_keys.map((ck) => (
                        <th key={ck} className={cn("whitespace-nowrap px-3 py-2 text-right font-normal", ck === PIVOT_OTHER && "italic")} title={label(data.col, ck, data.hidden_cols ?? 0)}>
                          {label(data.col, ck, data.hidden_cols ?? 0)}
                        </th>
                      ))}
                      <th className="sticky right-0 z-10 bg-card px-3 py-2 text-right font-medium text-foreground">Total</th>
                    </tr>
                  </thead>
                  <tbody>
                    {pageRows.map((rk) => (
                      <tr key={rk} className="border-b border-border/60">
                        <td className={cn("sticky left-0 z-10 max-w-[260px] truncate whitespace-nowrap bg-card px-3 py-2", rk === PIVOT_OTHER && "italic text-muted-foreground")} title={label(data.row, rk, data.hidden_rows ?? 0)}>
                          {label(data.row, rk, data.hidden_rows ?? 0)}
                        </td>
                        {data.col_keys.map((ck) => {
                          const v = cellMap.get(`${rk}\x1f${ck}`);
                          const heat = v != null && v > 0 && maxCell > 0 && rk !== PIVOT_OTHER && ck !== PIVOT_OTHER ? 0.04 + Math.min(1, v / maxCell) * 0.4 : 0;
                          return (
                            <td key={ck} className="px-3 py-2 text-right tabular-nums" style={heat ? { backgroundColor: `hsl(var(--primary) / ${heat.toFixed(3)})` } : undefined}>
                              {v == null ? <span className="text-muted-foreground/40">·</span> : fmt(v)}
                            </td>
                          );
                        })}
                        <td className="sticky right-0 z-10 bg-card px-3 py-2 text-right font-medium tabular-nums">{fmt(data.row_totals[rk])}</td>
                      </tr>
                    ))}
                    <tr className="font-medium">
                      <td className="sticky left-0 z-10 bg-card px-3 py-2">Total</td>
                      {data.col_keys.map((ck) => <td key={ck} className="px-3 py-2 text-right tabular-nums">{fmt(data.col_totals[ck])}</td>)}
                      <td className="sticky right-0 z-10 bg-card px-3 py-2 text-right tabular-nums">{fmt(data.grand_total)}</td>
                    </tr>
                  </tbody>
                </table>
              </TableScroll>
            )}</Paged>
          </div>
          <p className="text-xs leading-relaxed text-muted-foreground">
            Every call of the period counts, cache hits included, except in average time, which counts successful calls only. Days and hours are in UTC.
            {data.ratio ? " Totals of a rate or an average are taken over all the calls they cover, never added up." : ""}
          </p>
        </>
      )}
    </div>
  );
}

function Choice({ label, value, onChange, options }: { label: string; value: string; onChange: (v: string) => void; options: { id: string; label: string }[] }) {
  return (
    <div>
      <div className="mb-1 text-xs text-muted-foreground">{label}</div>
      <Select value={value} onValueChange={onChange}>
        <SelectTrigger aria-label={label} className="h-[34px] text-sm"><SelectValue /></SelectTrigger>
        <SelectContent>
          {options.map((o) => <SelectItem key={o.id} value={o.id} className="text-sm">{o.label}</SelectItem>)}
        </SelectContent>
      </Select>
    </div>
  );
}

