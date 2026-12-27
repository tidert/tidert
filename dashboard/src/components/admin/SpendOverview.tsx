import { ReactNode, useMemo } from "react";
import { Link } from "react-router-dom";
import { Area, ComposedChart, Bar, BarChart, CartesianGrid, Line, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { StatCard } from "@/components/admin/Primitives";
import { DeltaLine } from "@/components/admin/PeriodControl";
import { TabLink } from "@/components/admin/TabbedCard";
import { cn } from "@/lib/utils";
import { usdTick, AreaFill, PREVIOUS, SERIES, Swatch, bandCursor, dayLabel, grid, gridX, labelWidth, lineCursor, makeTip, margin, xAxis, yAxis } from "@/components/charts/kit";
import { useUserDirectory } from "@/lib/api/auth";
import { useUsageByApp, useUsageRequestsAdmin, useUsageSummary, useUsageTimeline, useUsageTopUsers } from "@/lib/api/usage";
import { useTraceStats } from "@/lib/api/traces";
import { delta } from "@/lib/delta";
import { withOngoingLast, type Period } from "@/lib/period";
import { count, tokenParts, usd } from "@/lib/spend";

const TOP = 5;

const seconds = (ms: number) => (ms >= 1000 ? `${(ms / 1000).toFixed(1)} s` : `${Math.round(ms)} ms`);

const SpendTip = makeTip({
  title: (d) => dayLabel(d),
  value: (v) => usd(v),
  name: (k) => (k === "current" ? "Spend" : k === "partial" ? "Today, so far" : "Previous period"),
  dashed: (k) => k !== "current",
  hide: (k, row) => k === "partial" && row.current != null,
});
const TopUserTip = makeTip({ title: (_, row) => String(row?.label ?? ""), value: (v) => usd(v), name: () => "Spend" });

export function Panel({ title, action, children, className, label }: { title: ReactNode; action?: ReactNode; children: ReactNode; className?: string; label?: string }) {
  return (
    <section aria-label={label} className={cn("surface flex min-h-0 flex-col rounded-xl p-4", className)}>
      <div className="mb-3 flex shrink-0 items-baseline justify-between gap-2">
        <h2 className="text-sm font-medium">{title}</h2>
        {action}
      </div>
      <div className="flex min-h-0 flex-1 flex-col">{children}</div>
    </section>
  );
}

export function SpendOverview({ period, attention, live }: { period: Period; attention: ReactNode; live: ReactNode }) {
  const span = period.span;
  const now = useUsageSummary(span);
  const before = useUsageSummary(period.previous.span, period.compare);
  const spend = useUsageTimeline("cost_usd", span);
  const spendBefore = useUsageTimeline("cost_usd", period.previous.span);
  const topUsers = useUsageTopUsers("cost_usd", span, TOP);
  const apps = useUsageByApp(span, 20);
  const calls = useUsageRequestsAdmin({ limit: 1, days: span });
  const callsBefore = useUsageRequestsAdmin({ limit: 1, days: period.previous.span });
  const traceStats = useTraceStats(span);

  const rows = useMemo(() => {
    const prev = spendBefore.data?.series ?? [];
    return withOngoingLast((spend.data?.series ?? []).map((p, i) => ({ date: p.date, current: p.value, previous: prev[i]?.value ?? 0 })), "current", period.id !== "custom");
  }, [spend.data, spendBefore.data, period.id]);
  const t = now.data?.totals;
  const b = period.compare ? before.data?.totals : undefined;
  const billed = (x?: typeof t) => (x ? (x.billed_usd ?? x.cost_usd) : undefined);
  const sample = Math.min(t?.requests ?? 0, b?.requests ?? 0);
  const directory = useUserDirectory();
  const users = (topUsers.data?.users ?? []).slice(0, TOP).map((u) => {
    const known = directory.data?.get(u.user_id);
    return { ...u, label: known?.email || known?.display_name || u.user_id };
  });
  const cs = calls.data?.summary;
  const csb = period.compare ? callsBefore.data?.summary : undefined;
  const failRate = (x?: typeof cs) => (x && x.requests > 0 ? (x.errors ?? 0) / x.requests : undefined);
  const latency = (x?: typeof cs) => (x && x.requests > 0 ? x.avg_latency_ms : undefined);
  const tools = traceStats.data?.tools ?? [];
  const toolCalls = tools.reduce((n, t) => n + t.calls, 0);
  const toolErrors = tools.reduce((n, t) => n + t.errors, 0);
  const keptFrom = traceStats.data?.kept_from_ns && traceStats.data.from_ns && traceStats.data.kept_from_ns > traceStats.data.from_ns ? new Date(traceStats.data.kept_from_ns / 1e6) : undefined;
  const appRows = [...(apps.data?.apps ?? [])].sort((a, b) => b.cost_usd - a.cost_usd);
  const maxApp = appRows[0]?.cost_usd ?? 0;

  return (
    <div className="flex flex-col gap-4 lg:min-h-0 lg:flex-1">
      <div className="grid shrink-0 grid-cols-2 gap-3 sm:grid-cols-4 xl:grid-cols-8">
        <StatCard
          compact
          label="Spend"
          value={t ? usd(billed(t)!) : "—"}
          hint={period.label}
          accent="primary"
          delta={<DeltaLine compact period={period} {...delta(billed(t), billed(b), { better: "neutral", format: usd })} />}
        />
        <StatCard
          compact
          label="Requests"
          value={t ? count(t.requests) : "—"}
          hint={period.label}
          delta={<DeltaLine compact period={period} {...delta(t?.requests, b?.requests, { better: "neutral", format: count })} />}
        />
        <StatCard
          compact
          label="Failed calls"
          value={cs ? count(cs.errors ?? 0) : "—"}
          hint={failRate(cs) !== undefined ? `${(failRate(cs)! * 100).toFixed(1)}% of calls` : period.label}
          accent={cs && (cs.errors ?? 0) > 0 ? "destructive" : undefined}
          delta={<DeltaLine compact period={period} {...delta(failRate(cs), failRate(csb), { better: "down", rate: true, sample: Math.min(cs?.requests ?? 0, csb?.requests ?? 0), minSample: 20, format: (v) => `${(v * 100).toFixed(1)}%` })} />}
        />
        <StatCard
          compact
          label="Avg latency"
          value={latency(cs) !== undefined ? seconds(latency(cs)!) : "—"}
          hint="per call"
          title="Average time of a call, the provider's answer included"
          delta={<DeltaLine compact period={period} {...delta(latency(cs), latency(csb), { better: "down", format: seconds })} />}
        />
        <StatCard
          compact
          label="Tokens"
          value={t ? count(t.tokens_total) : "—"}
          hint={(t && tokenParts(t, true)) ?? period.label}
          title={t && tokenParts(t)}
          delta={<DeltaLine compact period={period} {...delta(t?.tokens_total, b?.tokens_total, { better: "neutral", format: count })} />}
        />
        <StatCard
          compact
          label="From cache"
          value={t?.cache_hit_rate !== undefined ? `${Math.round(t.cache_hit_rate * 100)}%` : "—"}
          hint={t?.cache_read_tokens !== undefined ? `${count(t.cache_read_tokens)} tokens` : period.label}
          title={t?.cache_read_tokens !== undefined ? `${count(t.cache_read_tokens)} input tokens read from the provider's cache` : undefined}
          accent={t?.cache_hit_rate === undefined ? undefined : t.cache_hit_rate >= 0.5 ? "accent" : t.cache_hit_rate > 0 ? "warning" : undefined}
          delta={<DeltaLine compact period={period} {...delta(t?.cache_hit_rate, b?.cache_hit_rate, { better: "up", rate: true, sample, minSample: 20, format: (v) => `${Math.round(v * 100)}%` })} />}
        />
        <StatCard
          compact
          label="Active users"
          value={now.data ? now.data.active_users : "—"}
          hint={period.label}
          delta={<DeltaLine compact period={period} {...delta(now.data?.active_users, period.compare ? before.data?.active_users : undefined, { better: "up" })} />}
        />
        <StatCard
          compact
          label="Tool calls"
          value={toolCalls > 0 ? `${traceStats.data?.complete === false ? "≈ " : ""}${count(toolCalls)}` : "—"}
          hint={
            toolCalls > 0
              ? `${count(toolErrors)} failed (${((toolErrors / toolCalls) * 100).toFixed(1)}%)${keptFrom ? `, since ${keptFrom.toLocaleDateString([], { day: "numeric", month: "short" })}` : ""}`
              : "no traces yet"
          }
          title="Counted from traces: the TideRT runtime sends them, and so can any app with OpenTelemetry"
          accent={toolErrors > 0 ? "destructive" : undefined}
        />
      </div>

      <div className="grid gap-4 lg:min-h-0 lg:flex-1 lg:grid-cols-3 lg:grid-rows-[minmax(0,1fr)_minmax(0,1fr)]">
        <Panel
          className="h-72 lg:col-span-2 lg:h-auto"
          title="Spend per day"
          action={
            <div className="flex items-center gap-4 text-xs text-muted-foreground">
              <span className="flex items-center gap-1.5"><Swatch color={SERIES[0]} />{period.label}</span>
              {period.compare && <span className="flex items-center gap-1.5"><Swatch color={PREVIOUS} dashed />{period.previousLabel}</span>}
            </div>
          }
        >
          <div className="min-h-0 flex-1">
            <ResponsiveContainer width="100%" height="100%">
              <ComposedChart data={rows} margin={margin}>
                <AreaFill id="spendFill" color={SERIES[0]} />
                <CartesianGrid {...grid} />
                <XAxis dataKey="date" {...xAxis} tickFormatter={dayLabel} interval="preserveStartEnd" minTickGap={28} />
                <YAxis {...yAxis} width={52} tickFormatter={usdTick} />
                <Tooltip cursor={lineCursor} content={<SpendTip />} />
                <Area type="monotone" dataKey="current" stroke={SERIES[0]} strokeWidth={2} fill="url(#spendFill)" activeDot={{ r: 4, strokeWidth: 2, stroke: "hsl(var(--card))" }} isAnimationActive={false} />
                <Line type="monotone" dataKey="partial" stroke={SERIES[0]} strokeDasharray="3 4" strokeWidth={2} dot={false} activeDot={{ r: 4, strokeWidth: 2, stroke: "hsl(var(--card))" }} legendType="none" isAnimationActive={false} />
                {period.compare && <Line type="monotone" dataKey="previous" stroke={PREVIOUS} strokeOpacity={0.7} strokeDasharray="4 4" strokeWidth={1.5} dot={false} activeDot={false} isAnimationActive={false} />}
              </ComposedChart>
            </ResponsiveContainer>
          </div>
        </Panel>

        {attention}

        {live}

        <Panel title="Top users by spend" label="Top users by spend" action={<TabLink to="/users">All users →</TabLink>} className="h-64 lg:h-auto">
          {users.length === 0 ? (
            <p className="m-auto text-sm text-muted-foreground">No spend in this period.</p>
          ) : (
            <div className="min-h-0 flex-1">
              <ResponsiveContainer width="100%" height="100%">
                <BarChart data={users} layout="vertical" margin={{ top: 0, right: 12, bottom: 0, left: 0 }} barCategoryGap={6}>
                  <CartesianGrid {...gridX} />
                  <XAxis type="number" {...xAxis} tickFormatter={usdTick} />
                  <YAxis type="category" dataKey="label" {...yAxis} tickCount={undefined} width={labelWidth(users.map((u) => u.label), 150)} tickFormatter={(u: string) => (u.length > 22 ? `${u.slice(0, 21)}…` : u)} />
                  <Tooltip cursor={bandCursor} content={<TopUserTip />} />
                  <Bar dataKey="value" fill={SERIES[0]} radius={[0, 4, 4, 0]} maxBarSize={18} isAnimationActive={false} />
                </BarChart>
              </ResponsiveContainer>
            </div>
          )}
        </Panel>

        <Panel title="Spend by application" label="Spend by application" action={appRows.length > TOP ? <TabLink to="/apps">All {appRows.length} apps →</TabLink> : <TabLink to="/apps">Apps →</TabLink>} className="h-64 lg:h-auto">
          {appRows.length === 0 ? (
            <p className="m-auto text-sm text-muted-foreground">No application has spent in this period.</p>
          ) : (
            <ul className="min-h-0 flex-1 space-y-2.5 overflow-hidden">
              {appRows.slice(0, TOP).map((a) => (
                <li key={a.app_id}>
                  <Link to={`/apps/${encodeURIComponent(a.app_id)}`} className="block rounded-md hover:bg-muted/40" title={`${count(a.requests)} requests · ${a.users} users · ${a.sessions} conversations`}>
                    <div className="flex items-baseline justify-between gap-2 text-sm">
                      <span className="truncate font-mono text-xs">{a.app_id}</span>
                      <span className="tabular-nums">{usd(a.cost_usd)}</span>
                    </div>
                    <div className="mt-1 h-1.5 rounded-full bg-muted">
                      <div className="h-1.5 rounded-full" style={{ background: SERIES[0], width: `${maxApp > 0 ? (a.cost_usd / maxApp) * 100 : 0}%` }} />
                    </div>
                  </Link>
                </li>
              ))}
            </ul>
          )}
        </Panel>
      </div>
    </div>
  );
}
