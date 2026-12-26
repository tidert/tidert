import { useEffect, useMemo, useState } from "react";
import { ArrowDown, ArrowLeftRight, ArrowUp, Check, Coins, Gauge, Layers, Search, Sparkles, TrendingDown, X, Zap } from "lucide-react";
import { PageContainer, SectionHeader } from "@/components/admin/Primitives";
import { ExportButton } from "@/components/admin/ExportButton";
import { GetStarted } from "@/components/admin/GetStarted";
import { SearchPicker } from "@/components/admin/SearchPicker";
import { PeriodControl } from "@/components/admin/PeriodControl";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { TableScroll } from "@/components/ui/table-scroll";
import { Paged } from "@/components/admin/Paged";
import { useModels, type ModelRow } from "@/lib/api/config";
import { useUsageByApp, useUsageTopModels } from "@/lib/api/usage";
import { useUserDirectory } from "@/lib/api/auth";
import { useCompare, type CompareProvider, type CompareResult, type CompareRow } from "@/lib/api/compare";
import { usePeriod } from "@/lib/period";
import { cn } from "@/lib/utils";

const MAX_CANDIDATES = 20;
const DEFAULT_CANDIDATES = 8;

export function money(v: number): string {
  const a = Math.abs(v);
  const sign = v < 0 ? "−" : "";
  if (a === 0) return "$0";
  if (a >= 100) return `${sign}$${a.toLocaleString(undefined, { maximumFractionDigits: 0 })}`;
  if (a >= 1) return `${sign}$${a.toFixed(2)}`;
  if (a >= 0.01) return `${sign}$${a.toFixed(4)}`;
  return `${sign}$${a.toPrecision(2)}`;
}

function per1M(v: number): string {
  const x = v * 1000;
  return x >= 1 ? `$${x.toFixed(2)}` : `$${x.toPrecision(2)}`;
}

function count(n: number): string {
  if (n >= 1e9) return `${(n / 1e9).toFixed(1)}B`;
  if (n >= 1e6) return `${(n / 1e6).toFixed(1)}M`;
  if (n >= 1e4) return `${(n / 1e3).toFixed(1)}k`;
  return n.toLocaleString();
}

function isPriced(m: ModelRow): boolean {
  return m.cost_per_1k_input_tokens > 0 || m.cost_per_1k_output_tokens > 0 || m.cost_per_1k_cache_read_tokens > 0 || m.cost_per_minute_audio > 0;
}

export default function Compare() {
  const control = usePeriod("30d");
  const period = control.period;
  const models = useModels();
  const top = useUsageTopModels(period.span, 100);
  const apps = useUsageByApp(period.span, 200);
  const users = useUserDirectory();
  const [source, setSource] = useState("");
  const [appId, setAppId] = useState("");
  const [userId, setUserId] = useState("");
  const [picked, setPicked] = useState<string[] | null>(null);
  const [filter, setFilter] = useState("");

  const catalogue = useMemo(() => [...(models.data?.rows ?? [])].sort((a, b) => a.alias.localeCompare(b.alias)), [models.data]);
  const used = useMemo(() => (top.data?.models ?? []).filter((m) => m.model), [top.data]);
  const sourceOptions = used.map((m) => ({ value: m.model, label: `${m.model} · ${count(m.requests)} calls` }));

  useEffect(() => {
    if (!source && used.length > 0) setSource(used[0].model);
  }, [source, used]);

  const defaults = useMemo(
    () => catalogue.filter((m) => m.alias !== source && isPriced(m)).slice(0, DEFAULT_CANDIDATES).map((m) => m.alias),
    [catalogue, source],
  );
  const candidates = (picked ?? defaults).filter((a) => a !== source);
  const toggle = (alias: string) => {
    const cur = picked ?? defaults;
    setPicked(cur.includes(alias) ? cur.filter((a) => a !== alias) : cur.length >= MAX_CANDIDATES ? cur : [...cur, alias]);
  };

  const q = useCompare({ source, candidates, span: period.span, userId: userId || undefined, appId: appId || undefined });
  const shown = catalogue.filter((m) => m.alias !== source && (!filter || `${m.alias} ${m.provider_slug} ${m.real_model_id}`.toLowerCase().includes(filter.toLowerCase())));
  const userOptions = Array.from(users.data?.entries() ?? []).map(([id, u]) => ({ value: id, label: u.email || u.display_name || id }));
  const appOptions = (apps.data?.apps ?? []).map((a) => ({ value: a.app_id, label: a.app_id }));
  const noTraffic = top.isSuccess && used.length === 0;

  return (
    <PageContainer>
      <SectionHeader
        docs="operate#compare"
        title="Compare"
        description="What your past traffic would have cost on other models, priced the way the gateway bills."
        action={
          <div className="flex items-center gap-2">
            {q.data && (
              <ExportButton
                rows={q.data.candidates}
                filename={`compare-${q.data.source}-${q.data.days}d`}
                columns={[
                  { key: "alias", label: "model" },
                  { key: "provider", label: "provider" },
                  { key: "real_model_id", label: "real_model_id" },
                  { key: "is_source", label: "current" },
                  { key: "cost_usd", label: "cost_usd" },
                  { key: "delta_usd", label: "delta_vs_current_usd" },
                  { key: "delta_pct", label: "delta_pct" },
                  { key: "cost_per_request_usd", label: "cost_per_call_usd" },
                  { key: "token_multiplier", label: "token_multiplier" },
                  { key: "has_price_tiers", label: "price_tiers" },
                  { key: "priced", label: "priced" },
                  { key: "found", label: "in_catalogue" },
                ]}
              />
            )}
            <PeriodControl control={control} />
          </div>
        }
      />

      {noTraffic ? (
        <GetStarted
          icon={ArrowLeftRight}
          title={`No traffic in ${period.id === "custom" ? period.label : `the ${period.label}`}`}
          description="Compare reprices the calls a model really served. Send calls through the gateway, or widen the period."
          docs="operate#compare"
          features={[
            { icon: Coins, title: "Priced like the bill", text: "Each call is repriced with the model's list, price tiers and token multiplier." },
            { icon: TrendingDown, title: "What you would save", text: "The difference against the model you use today, in dollars and percent." },
            { icon: Gauge, title: "Speed and failures", text: "The latency and error rate each candidate had on your own traffic." },
            { icon: Layers, title: "One app, one user", text: "Reprice only the traffic of an app or of a user." },
          ]}
        />
      ) : (
        <>
          <div className="mb-4 flex flex-wrap items-end gap-2">
            <SearchPicker label="current model" placeholder="Pick a model with traffic" options={sourceOptions} value={source} onSelect={(v) => { setSource(v); }} width="w-72" />
            <SearchPicker label="app" placeholder="Every app" options={appOptions} value={appId} onSelect={setAppId} />
            <SearchPicker label="user" placeholder="Every user" options={userOptions} value={userId} onSelect={setUserId} />
          </div>

          <section aria-label="Candidates" className="mb-5 rounded-xl border border-border bg-card">
            <div className="flex flex-wrap items-center gap-2 border-b border-border px-3 py-2">
              <span className="text-sm font-medium">Candidates</span>
              <span className="text-xs tabular-nums text-muted-foreground">{candidates.length} of {MAX_CANDIDATES}</span>
              <div className="relative ml-auto w-64">
                <Search className="absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
                <Input value={filter} onChange={(e) => setFilter(e.target.value)} placeholder="Find a model…" aria-label="Find a model" className="h-7 pl-7 text-xs" />
              </div>
              <Button variant="ghost" size="sm" className="h-7 text-xs" onClick={() => setPicked([])} disabled={candidates.length === 0}>Clear</Button>
            </div>
            <div className="flex max-h-44 flex-wrap gap-1.5 overflow-y-auto p-3">
              {shown.map((m) => {
                const on = candidates.includes(m.alias);
                const full = !on && candidates.length >= MAX_CANDIDATES;
                return (
                  <button
                    key={m.alias}
                    type="button"
                    aria-pressed={on}
                    disabled={full}
                    onClick={() => toggle(m.alias)}
                    title={isPriced(m) ? `${m.provider_slug} / ${m.real_model_id}` : "No price set for this model"}
                    className={cn(
                      "inline-flex h-7 items-center gap-1.5 rounded-md border px-2 text-xs transition-colors disabled:opacity-40",
                      on ? "border-primary/40 bg-primary/[0.08] text-foreground" : "border-border text-muted-foreground hover:bg-muted/50 hover:text-foreground",
                    )}
                  >
                    {on && <Check className="h-3 w-3 text-primary" />}
                    <span className="font-mono">{m.alias}</span>
                    <span className="tabular-nums text-muted-foreground">{isPriced(m) ? `${per1M(m.cost_per_1k_input_tokens)} / ${per1M(m.cost_per_1k_output_tokens)}` : "no price"}</span>
                  </button>
                );
              })}
              {shown.length === 0 && <span className="text-xs text-muted-foreground">No model matches.</span>}
            </div>
            <p className="border-t border-border px-3 py-1.5 text-[11px] text-muted-foreground">Prices per million input / output tokens.</p>
          </section>

          {q.error ? (
            <div role="alert" className="rounded-xl border border-destructive/30 bg-destructive/5 p-4 text-sm text-destructive">{(q.error as Error).message}</div>
          ) : !source ? null : candidates.length === 0 ? (
            <p className="rounded-xl border border-dashed border-border py-8 text-center text-sm text-muted-foreground">Pick at least one candidate.</p>
          ) : !q.data ? (
            <div className="space-y-2">{Array.from({ length: 5 }).map((_, i) => <div key={i} className="h-10 animate-pulse rounded-md bg-muted/40" />)}</div>
          ) : (
            <Results data={q.data} busy={q.isFetching} />
          )}
        </>
      )}
    </PageContainer>
  );
}

function Tile({ label, value, hint }: { label: string; value: string; hint?: string }) {
  return (
    <div className="rounded-lg border border-border bg-card px-3 py-2.5">
      <div className="text-xs text-muted-foreground">{label}</div>
      <div className="mt-1 text-lg font-semibold tabular-nums">{value}</div>
      {hint && <div className="mt-0.5 truncate text-xs text-muted-foreground" title={hint}>{hint}</div>}
    </div>
  );
}

export function Results({ data, busy }: { data: CompareResult; busy?: boolean }) {
  const v = data.volume;
  const rows = useMemo(() => {
    const priced = data.candidates.filter((c) => c.cost_usd !== null).sort((a, b) => (a.cost_usd ?? 0) - (b.cost_usd ?? 0));
    const rest = data.candidates.filter((c) => c.cost_usd === null);
    return [...priced, ...rest];
  }, [data.candidates]);
  const current = data.candidates.find((c) => c.is_source);
  const best = rows.find((c) => c.cost_usd !== null && !c.is_source);
  const max = Math.max(0, ...rows.map((c) => c.cost_usd ?? 0));
  const served = v.requests - v.cache_hits;
  const saving = current?.cost_usd != null && best?.cost_usd != null ? current.cost_usd - best.cost_usd : null;

  if (served === 0) {
    return (
      <p className="rounded-xl border border-dashed border-border py-8 text-center text-sm text-muted-foreground">
        {data.source} served no call{data.app_id ? ` for ${data.app_id}` : ""}{data.user_id ? " for this user" : ""} in this period.
      </p>
    );
  }

  return (
    <div className={cn("space-y-4 transition-opacity", busy && "opacity-60")}>
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Tile label="Billed" value={money(data.actual_cost_usd)} hint={`what ${data.source} was billed`} />
        <Tile label="At today's prices" value={data.source_list_cost_usd != null ? money(data.source_list_cost_usd) : "no price"} hint={`${data.source} repriced with its list today`} />
        <Tile label="Calls" value={count(v.requests)} hint={[v.cache_hits ? `${count(v.cache_hits)} from cache` : "", v.errors ? `${count(v.errors)} errors` : "", v.requests_above_a_price_tier ? `${count(v.requests_above_a_price_tier)} above a price tier` : ""].filter(Boolean).join(" · ") || `${v.users} user${v.users === 1 ? "" : "s"}, ${v.apps} app${v.apps === 1 ? "" : "s"}`} />
        <Tile label="Tokens" value={count(v.non_cached_input_tokens + v.cache_read_tokens + v.cache_write_tokens + v.completion_tokens)} hint={`${count(v.non_cached_input_tokens)} in · ${count(v.cache_read_tokens)} cached · ${count(v.completion_tokens)} out`} />
      </div>

      {best && saving !== null && (
        <div className={cn("flex items-center gap-2 rounded-lg border px-3 py-2 text-sm", saving > 0 ? "border-success/30 bg-success/5" : "border-border bg-muted/30")}>
          <Sparkles className={cn("h-4 w-4 shrink-0", saving > 0 ? "text-success" : "text-muted-foreground")} />
          {saving > 0 ? (
            <span>
              <span className="font-mono">{best.alias}</span> would have cost <span className="font-medium tabular-nums">{money(saving)}</span> less
              {best.delta_pct != null && <span className="tabular-nums"> ({Math.abs(best.delta_pct).toFixed(1)}%)</span>} on this traffic.
              {best.observed == null && <span className="text-muted-foreground"> It served none of your calls yet: check its answers before you switch.</span>}
            </span>
          ) : (
            <span><span className="font-mono">{data.source}</span> is already the cheapest of the models compared.</span>
          )}
        </div>
      )}

      <div className="overflow-hidden rounded-xl border border-border bg-card">
        <Paged rows={rows}>{(pageRows) => (
        <TableScroll surface={false}>
          <table className="w-full text-sm">
            <thead className="text-left text-xs text-muted-foreground">
              <tr className="border-b border-border">
                <th className="px-3 py-2 font-normal">Model</th>
                <th className="px-3 py-2 font-normal">Cost on this traffic</th>
                <th className="px-3 py-2 text-right font-normal">vs current</th>
                <th className="px-3 py-2 text-right font-normal">Per call</th>
                <th className="px-3 py-2 text-right font-normal" title="Measured on the calls this model really served in the period">Latency</th>
                <th className="px-3 py-2 text-right font-normal" title="Measured on the calls this model really served in the period">Errors</th>
              </tr>
            </thead>
            <tbody>
              {pageRows.map((c) => (
                <CandidateRow key={c.alias} c={c} max={max} best={best?.alias === c.alias && (saving ?? 0) > 0} />
              ))}
            </tbody>
          </table>
        </TableScroll>
        )}</Paged>
      </div>

      <Speed providers={data.providers ?? []} />

      <p className="text-xs leading-relaxed text-muted-foreground">
        Every call {data.source} served is repriced with each model's list: fresh input, cache reads and writes, output, audio, price tiers by call size and token multiplier.
        Calls answered from the response cache cost nothing on any model. Web searches and images are not repriced. No traffic was rerouted; a cheaper model can answer differently.
      </p>
    </div>
  );
}

export function duration(ms: number | null | undefined): string {
  if (ms == null) return "—";
  if (ms >= 10_000) return `${(ms / 1000).toFixed(0)} s`;
  if (ms >= 1000) return `${(ms / 1000).toFixed(1)} s`;
  if (ms < 1) return "<1 ms";
  return `${Math.round(ms)} ms`;
}

type SpeedField = "p50_latency_ms" | "p95_latency_ms" | "first_token_p50_ms" | "output_tokens_per_second" | "error_rate" | "requests";

const speedCols: { field: SpeedField; label: string; title: string; higherIsBetter: boolean }[] = [
  { field: "requests", label: "Calls", title: "Calls this provider answered, and its share of the model's calls", higherIsBetter: true },
  { field: "p50_latency_ms", label: "Median", title: "Half of its successful calls took less than this, from request to last byte", higherIsBetter: false },
  { field: "p95_latency_ms", label: "p95", title: "95% of its successful calls took less than this: what your slowest users feel", higherIsBetter: false },
  { field: "first_token_p50_ms", label: "First token", title: "Median time to the first token, on streamed calls", higherIsBetter: false },
  { field: "output_tokens_per_second", label: "Tokens/s", title: "Output tokens per second once the first token arrived, on streamed calls", higherIsBetter: true },
  { field: "error_rate", label: "Errors", title: "Calls that failed on this provider", higherIsBetter: false },
];

export function rankProviders(providers: CompareProvider[], minCalls: number) {
  const ranked = providers.filter((p) => p.requests >= minCalls);
  const pick = (key: SpeedField, higher: boolean) => {
    const vals = ranked.filter((p) => p[key] != null);
    if (vals.length < 2) return null;
    const best = vals.reduce((a, b) => ((higher ? (b[key] as number) > (a[key] as number) : (b[key] as number) < (a[key] as number)) ? b : a));
    return `${best.model}/${best.provider}`;
  };
  return {
    fastest: pick("p50_latency_ms", false),
    firstToken: pick("first_token_p50_ms", false),
    throughput: pick("output_tokens_per_second", true),
    reliable: pick("error_rate", false),
  };
}

function Speed({ providers }: { providers: CompareProvider[] }) {
  const [sort, setSort] = useState<{ field: SpeedField; asc: boolean }>({ field: "p50_latency_ms", asc: true });
  const [minCalls, setMinCalls] = useState(20);
  const badges = useMemo(() => rankProviders(providers, minCalls), [providers, minCalls]);
  const rows = useMemo(() => {
    const out = [...providers];
    out.sort((a, b) => {
      const x = a[sort.field], y = b[sort.field];
      if (x == null && y == null) return 0;
      if (x == null) return 1;
      if (y == null) return -1;
      return sort.asc ? (x as number) - (y as number) : (y as number) - (x as number);
    });
    return out;
  }, [providers, sort]);
  if (providers.length === 0) return null;
  const id = (p: CompareProvider) => `${p.model}/${p.provider}`;
  return (
    <section aria-label="Speed and reliability" className="space-y-2">
      <div className="flex flex-wrap items-end justify-between gap-2">
        <div>
          <h3 className="flex items-center gap-1.5 text-sm font-medium"><Zap className="h-4 w-4 text-muted-foreground" />Speed and reliability, by provider</h3>
          <p className="text-xs text-muted-foreground">Measured on the calls each provider really answered for these models in the period.</p>
        </div>
        <label className="flex items-center gap-2 text-xs text-muted-foreground">
          Rank providers with at least
          <Input aria-label="Minimum calls to rank" type="number" min={1} value={minCalls} onChange={(e) => setMinCalls(Math.max(1, Number(e.target.value) || 1))} className="h-7 w-16 text-xs" />
          calls
        </label>
      </div>
      <div className="overflow-hidden rounded-xl border border-border bg-card">
        <Paged rows={rows}>{(pageRows) => (
        <TableScroll surface={false}>
          <table className="w-full text-sm">
            <thead className="text-left text-xs text-muted-foreground">
              <tr className="border-b border-border">
                <th className="px-3 py-2 font-normal">Model / provider</th>
                {speedCols.map((c) => (
                  <th key={c.field} className="px-3 py-2 text-right font-normal" title={c.title} aria-sort={sort.field === c.field ? (sort.asc ? "ascending" : "descending") : "none"}>
                    <button type="button" className="inline-flex items-center gap-0.5 hover:text-foreground" onClick={() => setSort((s) => ({ field: c.field, asc: s.field === c.field ? !s.asc : !c.higherIsBetter }))}>
                      {c.label}
                      {sort.field === c.field && (sort.asc ? <ArrowUp className="h-3 w-3" /> : <ArrowDown className="h-3 w-3" />)}
                    </button>
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {pageRows.map((p) => {
                const few = p.requests < minCalls;
                const tags = [
                  badges.fastest === id(p) && "fastest",
                  badges.firstToken === id(p) && "quickest first token",
                  badges.throughput === id(p) && "most tokens/s",
                  badges.reliable === id(p) && "fewest errors",
                ].filter(Boolean) as string[];
                return (
                  <tr key={id(p)} className="border-b border-border/60 last:border-0">
                    <td className="px-3 py-2.5">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="whitespace-nowrap font-mono text-xs">{p.model}</span>
                        <span className="text-xs text-muted-foreground">via</span>
                        <span className="whitespace-nowrap text-xs font-medium">{p.provider}</span>
                        {tags.map((t) => <Badge key={t} className="h-5 bg-success/15 px-1.5 text-[10px] text-success hover:bg-success/15">{t}</Badge>)}
                        {few && <span className="text-[10px] text-muted-foreground" title="Too few calls to rank it">few calls</span>}
                      </div>
                      {p.handed_off > 0 && <div className="mt-0.5 text-[11px] text-warning">{count(p.handed_off)} call{p.handed_off === 1 ? "" : "s"} handed to another provider</div>}
                    </td>
                    <td className="px-3 py-2.5 text-right tabular-nums">
                      {count(p.requests)}
                      <div className="text-[11px] text-muted-foreground">{p.share > 0 && p.share < 0.001 ? "<0.1" : (p.share * 100).toFixed(p.share < 0.1 && p.share > 0 ? 1 : 0)}%</div>
                    </td>
                    <td className="px-3 py-2.5 text-right tabular-nums">{duration(p.p50_latency_ms)}</td>
                    <td className="px-3 py-2.5 text-right tabular-nums text-muted-foreground">{duration(p.p95_latency_ms)}</td>
                    <td className="px-3 py-2.5 text-right tabular-nums">
                      {p.first_token_p50_ms != null ? duration(p.first_token_p50_ms) : <span className="text-muted-foreground" title="No streamed call in the period">—</span>}
                      {p.first_token_p95_ms != null && <div className="text-[11px] text-muted-foreground">p95 {duration(p.first_token_p95_ms)}</div>}
                    </td>
                    <td className="px-3 py-2.5 text-right tabular-nums">{p.output_tokens_per_second != null ? Math.round(p.output_tokens_per_second).toLocaleString() : <span className="text-muted-foreground" title="No streamed call in the period">—</span>}</td>
                    <td className={cn("px-3 py-2.5 text-right tabular-nums", p.error_rate > 0.05 ? "text-destructive" : "text-muted-foreground")}>
                      {(p.error_rate * 100).toFixed(1)}%
                      {p.errors > 0 && <div className="text-[11px]">{count(p.errors)}</div>}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableScroll>
        )}</Paged>
      </div>
      <p className="text-xs leading-relaxed text-muted-foreground">
        Times count successful calls only, from the request to the last byte, cache hits left out. Total time grows with the length of the answer, so first token and tokens per second compare providers of different models more fairly.
        A call handed to another provider (refused key, timeout, error) counts for the provider that answered it.
      </p>
    </section>
  );
}

function CandidateRow({ c, max, best }: { c: CompareRow; max: number; best: boolean }) {
  const cheaper = (c.delta_usd ?? 0) < 0;
  const pct = c.cost_usd != null && max > 0 ? Math.max(2, (c.cost_usd / max) * 100) : 0;
  const note = !c.found ? "not in the catalogue" : !c.priced ? "no price set" : null;
  return (
    <tr className={cn("border-b border-border/60 last:border-0", c.is_source && "bg-muted/30")} data-current={c.is_source || undefined}>
      <td className="px-3 py-2.5">
        <div className="flex items-center gap-2">
          <span className="whitespace-nowrap font-mono text-xs">{c.alias}</span>
          {c.is_source && <Badge variant="secondary" className="h-5 px-1.5 text-[10px]">current</Badge>}
          {best && <Badge className="h-5 bg-success/15 px-1.5 text-[10px] text-success hover:bg-success/15">cheapest</Badge>}
          {c.has_price_tiers && <span className="text-[10px] text-muted-foreground" title="Its price changes above a call size">tiers</span>}
          {c.token_multiplier !== 1 && c.found && <span className="text-[10px] text-muted-foreground" title="Token multiplier">×{c.token_multiplier}</span>}
        </div>
        {c.provider && <div className="mt-0.5 truncate text-[11px] text-muted-foreground">{c.provider} / {c.real_model_id}</div>}
      </td>
      <td className="w-[34%] px-3 py-2.5">
        {note ? (
          <span className="inline-flex items-center gap-1 text-xs text-muted-foreground"><X className="h-3 w-3" />{note}</span>
        ) : (
          <div className="flex items-center gap-2">
            <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-muted">
              <div className={cn("h-full rounded-full", c.is_source ? "bg-muted-foreground/60" : cheaper ? "bg-success" : "bg-primary/70")} style={{ width: `${pct}%` }} />
            </div>
            <span className="w-20 text-right tabular-nums">{money(c.cost_usd ?? 0)}</span>
          </div>
        )}
      </td>
      <td className={cn("px-3 py-2.5 text-right tabular-nums", c.is_source || c.delta_usd == null ? "text-muted-foreground" : cheaper ? "text-success" : "text-warning")}>
        {c.is_source ? "—" : c.delta_usd == null ? "—" : (
          <>
            {c.delta_usd > 0 ? "+" : ""}{money(c.delta_usd)}
            {c.delta_pct != null && <span className="ml-1 text-xs">({c.delta_pct > 0 ? "+" : ""}{c.delta_pct.toFixed(1)}%)</span>}
          </>
        )}
      </td>
      <td className="px-3 py-2.5 text-right tabular-nums text-muted-foreground">{c.cost_usd != null && c.cost_per_request_usd != null ? money(c.cost_per_request_usd) : "—"}</td>
      <td className="px-3 py-2.5 text-right tabular-nums text-muted-foreground">
        {c.observed?.avg_latency_ms != null ? (c.observed.avg_latency_ms >= 1000 ? `${(c.observed.avg_latency_ms / 1000).toFixed(1)} s` : `${Math.round(c.observed.avg_latency_ms)} ms`) : <span title="This model served none of these calls in the period">no traffic</span>}
      </td>
      <td className={cn("px-3 py-2.5 text-right tabular-nums", (c.observed?.error_rate ?? 0) > 0.05 ? "text-destructive" : "text-muted-foreground")}>
        {c.observed?.error_rate != null ? `${(c.observed.error_rate * 100).toFixed(1)}%` : "—"}
      </td>
    </tr>
  );
}
