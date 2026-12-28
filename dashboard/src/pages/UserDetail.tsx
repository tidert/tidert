import { useMemo, useState } from "react";
import { Link, useParams } from "react-router-dom";
import { Area, ComposedChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { ArrowLeft, Check, Copy, GitBranch, MessagesSquare, RotateCcw, ShieldAlert } from "lucide-react";
import { AreaFill, SERIES, dayLabel, grid, lineCursor, makeTip, margin, usdTick, xAxis, yAxis } from "@/components/charts/kit";
import { PageContainer, SectionHeader, StatCard } from "@/components/admin/Primitives";
import { PeriodControl } from "@/components/admin/PeriodControl";
import { Paged } from "@/components/admin/Paged";
import { UserAvatar } from "@/components/admin/UserAvatar";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { TableScroll } from "@/components/ui/table-scroll";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { toast } from "@/components/ui/use-toast";
import { useAdminUser } from "@/lib/api/auth";
import { useAssignUserPlan, useCreditUserWallet, useResetUserQuota, useUserQuota } from "@/lib/api/users";
import { usePlans } from "@/lib/api/plans";
import {
  useUsageConversations,
  useUsageForecast,
  useUsagePivot,
  useUsageRequestsAdmin,
  useUsageUserApps,
} from "@/lib/api/usage";
import type { CounterRow, QuotaDefinition, UserQuotaView } from "@/lib/api/types";
import { GatewayApiError } from "@/lib/api/client";
import { count, counterValue, usd } from "@/lib/spend";
import { ago, useNow } from "@/lib/now";
import { usePeriod } from "@/lib/period";
import { cn } from "@/lib/utils";

type ChartMetric = "cost_usd" | "requests" | "tokens_total";

const METRIC_NAME: Record<ChartMetric, string> = { cost_usd: "Spend", requests: "Requests", tokens_total: "Tokens" };

const METRIC_LABEL: Record<string, string> = {
  requests: "Requests",
  tokens_total: "Tokens",
  tokens_input: "Input tokens",
  tokens_output: "Output tokens",
  cost_usd: "Spend",
  messages: "Messages",
  audio_seconds: "Audio seconds",
  transcriptions: "Transcriptions",
};

const WINDOW_LABEL: Record<string, string> = {
  per_minute: "per minute",
  per_hour: "per hour",
  per_day: "per day",
  per_week: "per week",
  per_month: "per month",
  per_cycle: "per billing period",
};

const WINDOWS = ["per_minute", "per_hour", "per_day", "per_week", "per_month"] as const;

function formatMetric(metric: ChartMetric, v: number): string {
  if (metric === "cost_usd") return usd(v);
  if (metric === "tokens_total") return count(v);
  return Math.round(v).toLocaleString();
}

function formatLatency(ms: number | null | undefined): string {
  if (ms == null || ms <= 0) return "—";
  if (ms < 1000) return `${Math.round(ms)} ms`;
  return `${(ms / 1000).toFixed(2)} s`;
}

function shortDate(iso: string): string {
  return new Date(iso).toLocaleDateString("en-US", { month: "short", day: "numeric", year: "numeric" });
}

function errMsg(e: unknown): string {
  if (e instanceof GatewayApiError) return typeof e.detail === "string" ? e.detail : e.message;
  if (e instanceof Error) return e.message;
  return String(e);
}

function liveCounter(counters: CounterRow[], metric: string, window: string, now: number): number {
  let best: CounterRow | undefined;
  for (const c of counters) {
    if (c.metric !== metric || c.window !== window) continue;
    if (new Date(c.bucket_end).getTime() <= now) continue;
    if (!best || c.bucket_end > best.bucket_end) best = c;
  }
  return best?.value ?? 0;
}

type Limit = { metric: string; window: string; limit: number; used: number };

function limitsOf(def: QuotaDefinition | null | undefined, counters: CounterRow[], now: number): Limit[] {
  if (!def) return [];
  const out: Limit[] = [];
  for (const metric of Object.keys(METRIC_LABEL)) {
    const m = def[metric as keyof QuotaDefinition];
    if (!m || typeof m !== "object") continue;
    for (const window of WINDOWS) {
      const rule = (m as Record<string, { limit?: number } | undefined>)[window];
      if (!rule?.limit || rule.limit <= 0) continue;
      out.push({ metric, window, limit: rule.limit, used: liveCounter(counters, metric, window, now) });
    }
  }
  return out;
}

export default function UserDetail() {
  const { userId = "" } = useParams<{ userId: string }>();
  const now = useNow(15_000);
  const control = usePeriod("30d");
  const period = control.period;
  const span = period.span;
  const [chartMetric, setChartMetric] = useState<ChartMetric>("cost_usd");

  const user = useAdminUser(userId);
  const quota = useUserQuota(userId);
  const requestsQ = useUsageRequestsAdmin({ limit: 1, days: span, userId });
  const convQ = useUsageConversations(span, undefined, userId);
  const pivotQ = useUsagePivot({
    row: "model",
    col: "day",
    value: chartMetric,
    days: span,
    maxRows: 8,
    maxCols: Math.min(period.days + 2, 92),
    userId,
  });

  const u = user.data;
  const name = u?.display_name || u?.email || userId;
  const sum = requestsQ.data?.summary;
  const requests = sum?.requests ?? 0;
  const errors = sum?.errors ?? 0;
  const tokensIn = sum?.prompt_tokens ?? 0;
  const tokensOut = sum?.completion_tokens ?? 0;
  const successPct = requests > 0 ? ((requests - errors) / requests) * 100 : 0;
  const sessions = convQ.data?.total_sessions ?? 0;

  const daily = useMemo(() => {
    const p = pivotQ.data;
    if (!p) return [];
    return [...p.col_keys]
      .filter((k) => k !== "__other__" && k !== "unknown")
      .sort((a, b) => a.localeCompare(b))
      .map((day) => ({ date: day, value: Number(p.col_totals[day] ?? 0) }));
  }, [pivotQ.data]);

  const models = useMemo(() => {
    const p = pivotQ.data;
    if (!p) return [];
    const rows = p.row_keys
      .filter((k) => k !== "__other__")
      .map((id) => ({ id, value: Number(p.row_totals[id] ?? 0) }))
      .filter((r) => r.value > 0)
      .sort((a, b) => b.value - a.value);
    const total = rows.reduce((s, r) => s + r.value, 0);
    const max = rows[0]?.value ?? 0;
    return rows.map((r) => ({ ...r, share: total > 0 ? (r.value / total) * 100 : 0, width: max > 0 ? (r.value / max) * 100 : 0 }));
  }, [pivotQ.data]);

  const ChartTip = useMemo(
    () => makeTip({ title: (d) => dayLabel(d), value: (v) => formatMetric(chartMetric, v), name: () => METRIC_NAME[chartMetric] }),
    [chartMetric],
  );

  const block = quota.data?.usage.block_info ?? null;
  const blockedUntil = block ? new Date(block.until).getTime() : 0;
  const blocked = !!quota.data?.usage.blocked && (!block || blockedUntil > now);

  return (
    <PageContainer>
      <div className="mb-3">
        <Link to="/users" className="inline-flex items-center gap-1.5 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground">
          <ArrowLeft className="h-3.5 w-3.5" />
          <span>Users</span>
        </Link>
      </div>

      <SectionHeader
        docs="monitor#users"
        title={name}
        description={u?.email ?? userId}
        action={
          <div className="flex flex-wrap items-center gap-2">
            <Button asChild variant="outline" size="sm" className="h-8 gap-1.5 text-xs">
              <Link to={`/sessions?user_id=${encodeURIComponent(userId)}`}>
                <MessagesSquare className="h-3.5 w-3.5" />
                <span>Sessions</span>
              </Link>
            </Button>
            <Button asChild variant="outline" size="sm" className="h-8 gap-1.5 text-xs">
              <Link to={`/traces?user_id=${encodeURIComponent(userId)}`}>
                <GitBranch className="h-3.5 w-3.5" />
                <span>Traces</span>
              </Link>
            </Button>
            <PeriodControl control={control} />
          </div>
        }
      />

      <section className="surface mb-5 flex flex-wrap items-center gap-x-6 gap-y-4 rounded-xl p-5">
        <div className="flex min-w-0 flex-1 items-center gap-4">
          <UserAvatar name={u?.display_name} email={u?.email} id={userId} size="lg" />
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="truncate text-lg font-semibold tracking-tight text-foreground">{user.isLoading ? "\u00a0" : name}</h2>
              <StatusPill loading={user.isLoading || quota.isLoading} seen={!!u} blocked={blocked} />
            </div>
            <div className="mt-0.5 flex flex-wrap items-center gap-x-2 text-sm text-muted-foreground">
              {u?.email && u.display_name && <span className="truncate">{u.email}</span>}
              {u?.email && u.display_name && <span className="text-muted-foreground/50">·</span>}
              {u || user.isLoading ? <CopyId value={userId} /> : <span>Their plan and wallet can be set before their first call.</span>}
            </div>
          </div>
        </div>
        <dl className="grid grid-cols-3 gap-x-8 gap-y-1 text-sm">
          <dt className="text-xs text-muted-foreground">Plan</dt>
          <dt className="text-xs text-muted-foreground">First seen</dt>
          <dt className="text-xs text-muted-foreground">Last active</dt>
          <dd className="font-medium text-foreground"><PlanName quota={quota.data} /></dd>
          <dd className="font-medium text-foreground">{u ? shortDate(u.first_seen_at) : "—"}</dd>
          <dd className="font-medium text-foreground" title={u ? new Date(u.last_seen_at).toLocaleString() : undefined}>{u ? ago(now, u.last_seen_at) : "—"}</dd>
        </dl>
      </section>

      {user.error && <ErrorPanel err={user.error} />}

      {blocked && block && <BlockBanner block={block} />}

      <div className="mb-5 grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-6">
        <StatCard compact label="Spend" value={usd(sum?.cost_usd ?? 0)} hint={requests > 0 ? `${usd((sum?.cost_usd ?? 0) / requests)} per call` : period.label} accent="primary" />
        <StatCard compact label="Requests" value={requests.toLocaleString()} hint={sum?.distinct_models ? `${sum.distinct_models} model${sum.distinct_models === 1 ? "" : "s"}` : period.label} />
        <StatCard compact label="Tokens" value={count(tokensIn + tokensOut)} hint={`${count(tokensIn)} in · ${count(tokensOut)} out`} />
        <StatCard compact label="Sessions" value={sessions.toLocaleString()} hint={sessions > 0 ? `${convQ.data!.avg_events_per_session.toFixed(1)} calls on average` : period.label} />
        <StatCard compact label="Avg latency" value={formatLatency(sum?.avg_latency_ms)} hint="per call" />
        <StatCard
          compact
          label="Success rate"
          value={requests > 0 ? `${successPct.toFixed(successPct === 100 ? 0 : 1)}%` : "—"}
          hint={`${errors.toLocaleString()} failed`}
          accent={requests > 0 && successPct < 95 ? "destructive" : undefined}
        />
      </div>

      <div className="mb-5 grid gap-4 lg:grid-cols-3">
        <section className="surface flex flex-col rounded-xl p-4 lg:col-span-2">
          <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
            <div>
              <h2 className="text-sm font-medium text-foreground">Daily activity</h2>
              <p className="text-xs text-muted-foreground">{METRIC_NAME[chartMetric]} per day, {period.label}</p>
            </div>
            <div role="group" aria-label="Chart metric" className="inline-flex rounded-lg border border-border/70 bg-muted/30 p-0.5 text-xs">
              {(["cost_usd", "requests", "tokens_total"] as const).map((m) => (
                <button
                  key={m}
                  type="button"
                  aria-pressed={chartMetric === m}
                  onClick={() => setChartMetric(m)}
                  className={cn(
                    "rounded-md px-2.5 py-1 font-medium transition-colors",
                    chartMetric === m ? "bg-card text-foreground shadow-sm" : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  {METRIC_NAME[m]}
                </button>
              ))}
            </div>
          </div>
          <div className="h-64 w-full flex-1">
            {pivotQ.isLoading ? (
              <div className="h-full animate-pulse rounded-lg bg-muted/30" />
            ) : daily.length > 0 ? (
              <ResponsiveContainer width="100%" height="100%">
                <ComposedChart data={daily} margin={margin}>
                  <AreaFill id="userDailyFill" color={SERIES[0]} />
                  <CartesianGrid {...grid} />
                  <XAxis dataKey="date" {...xAxis} tickFormatter={dayLabel} interval="preserveStartEnd" minTickGap={28} />
                  <YAxis {...yAxis} width={54} tickFormatter={(v: number) => (chartMetric === "cost_usd" ? usdTick(v) : count(v))} />
                  <Tooltip cursor={lineCursor} content={<ChartTip />} />
                  <Area type="monotone" dataKey="value" stroke={SERIES[0]} strokeWidth={2} fill="url(#userDailyFill)" activeDot={{ r: 4, strokeWidth: 2, stroke: "hsl(var(--card))" }} isAnimationActive={false} />
                </ComposedChart>
              </ResponsiveContainer>
            ) : (
              <div className="flex h-full items-center justify-center text-xs text-muted-foreground">No activity in this period.</div>
            )}
          </div>
        </section>

        <PlanCard userId={userId} quota={quota.data} loading={quota.isLoading} error={quota.error} now={now} />
      </div>

      <div className="grid gap-4 lg:grid-cols-3">
        <AppsCard userId={userId} span={span} periodLabel={period.label} />
        <div className="space-y-4">
          <WalletCard userId={userId} quota={quota.data} loading={quota.isLoading} />
          <section className="surface rounded-xl p-4">
            <div className="mb-3">
              <h2 className="text-sm font-medium text-foreground">Models used</h2>
              <p className="text-xs text-muted-foreground">Ranked by {METRIC_NAME[chartMetric].toLowerCase()}</p>
            </div>
            {pivotQ.isLoading ? (
              <div className="space-y-2.5">
                {Array.from({ length: 4 }).map((_, i) => <div key={i} className="h-9 animate-pulse rounded-md bg-muted/30" />)}
              </div>
            ) : models.length > 0 ? (
              <ul className="space-y-3">
                {models.slice(0, 6).map((m) => (
                  <li key={m.id}>
                    <div className="flex items-baseline justify-between gap-2 text-xs">
                      <span className="min-w-0 truncate font-mono font-medium text-foreground" title={m.id}>{m.id}</span>
                      <span className="shrink-0 tabular-nums">
                        <span className="font-medium text-foreground">{formatMetric(chartMetric, m.value)}</span>
                        <span className="ml-1.5 text-muted-foreground">{m.share.toFixed(0)}%</span>
                      </span>
                    </div>
                    <div className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-muted">
                      <div className="h-full rounded-full" style={{ width: `${m.width}%`, background: SERIES[0] }} />
                    </div>
                  </li>
                ))}
              </ul>
            ) : (
              <p className="py-10 text-center text-xs text-muted-foreground">No model calls in this period.</p>
            )}
          </section>
        </div>
      </div>
    </PageContainer>
  );
}

function BlockBanner({ block }: { block: NonNullable<UserQuotaView["usage"]["block_info"]> }) {
  const now = useNow(1000);
  const until = new Date(block.until).getTime();
  return (
    <div role="alert" className="mb-5 flex flex-wrap items-center gap-3 rounded-xl border border-destructive/40 bg-destructive/[0.07] px-4 py-3 text-sm">
      <ShieldAlert className="h-4 w-4 shrink-0 text-destructive" />
      <div className="min-w-0 flex-1">
        <span className="font-medium text-foreground">Blocked by their plan.</span>{" "}
        <span className="text-muted-foreground">
          {METRIC_LABEL[block.metric] ?? block.metric} {WINDOW_LABEL[block.window] ?? block.window} reached {counterValue(block.metric, block.actual)} of {counterValue(block.metric, block.limit)}.
          {until > now && until - now < 365 * 86_400_000 ? ` Lifts in ${countdown(until - now)}, or right away with a reset or a wallet top-up.` : " Lifts with a reset or a wallet top-up."}
        </span>
      </div>
    </div>
  );
}

function countdown(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (d > 0) return `${d} d ${h} h`;
  if (h > 0) return `${h} h ${m} min`;
  if (m > 0) return `${m} min ${s % 60} s`;
  return `${s % 60} s`;
}

function StatusPill({ loading, seen, blocked }: { loading: boolean; seen: boolean; blocked: boolean }) {
  if (loading) return null;
  const [label, dot, tone] = blocked
    ? ["Blocked", "bg-destructive", "text-destructive ring-destructive/30 bg-destructive/10"]
    : seen
      ? ["Active", "bg-success", "text-success ring-success/25 bg-success/10"]
      : ["Not seen yet", "bg-muted-foreground/60", "text-muted-foreground ring-border bg-muted/40"];
  return (
    <span className={cn("inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-[11px] font-medium ring-1 ring-inset", tone)}>
      <span className={cn("h-1.5 w-1.5 rounded-full", dot)} />
      {label}
    </span>
  );
}

function CopyId({ value }: { value: string }) {
  const [done, setDone] = useState(false);
  return (
    <button
      type="button"
      onClick={() => {
        navigator.clipboard?.writeText(value).then(() => {
          setDone(true);
          setTimeout(() => setDone(false), 1500);
        });
      }}
      className="inline-flex items-center gap-1 rounded font-mono text-xs text-muted-foreground transition-colors hover:text-foreground"
      title="Copy the user id"
    >
      {value}
      {done ? <Check className="h-3 w-3 text-success" /> : <Copy className="h-3 w-3" />}
    </button>
  );
}

function PlanName({ quota }: { quota: UserQuotaView | undefined }) {
  const plans = usePlans();
  if (!quota) return <>—</>;
  const plan = quota.plan_id ? plans.data?.find((p) => p.id === quota.plan_id) : plans.data?.find((p) => p.is_default);
  return (
    <span className="inline-flex items-center gap-1.5">
      {plan?.name ?? quota.plan_id ?? "—"}
      {!quota.plan_id && plan && <span className="text-xs font-normal text-muted-foreground">default</span>}
      {quota.has_override && <span className="text-xs font-normal text-muted-foreground">custom limits</span>}
    </span>
  );
}

function PlanCard({ userId, quota, loading, error, now }: { userId: string; quota: UserQuotaView | undefined; loading: boolean; error: unknown; now: number }) {
  const plans = usePlans();
  const assign = useAssignUserPlan(userId);
  const reset = useResetUserQuota();
  const forecast = useUsageForecast(userId, 7);

  const limits = useMemo(() => limitsOf(quota?.effective_limits, quota?.usage.counters ?? [], now), [quota, now]);
  const budget = limits.find((l) => l.metric === "cost_usd" && l.window === "per_month");
  const others = limits.filter((l) => l !== budget);
  const defaultPlan = plans.data?.find((p) => p.is_default);

  const onAssign = async (planId: string) => {
    try {
      await assign.mutateAsync({ plan_id: planId });
      toast({ title: `Moved to ${plans.data?.find((p) => p.id === planId)?.name ?? planId}` });
    } catch (e) {
      toast({ title: "The plan was not changed", description: errMsg(e), variant: "destructive" });
    }
  };
  const onReset = async () => {
    try {
      await reset.mutateAsync(userId);
      toast({ title: "Counters reset" });
    } catch (e) {
      toast({ title: "The counters were not reset", description: errMsg(e), variant: "destructive" });
    }
  };

  return (
    <section className="surface flex flex-col rounded-xl p-4">
      <div className="mb-4 flex items-start justify-between gap-3">
        <div>
          <h2 className="text-sm font-medium text-foreground">Plan and limits</h2>
          <p className="text-xs text-muted-foreground">Live counters, refreshed every 5 s</p>
        </div>
        <Select value={quota?.plan_id ?? defaultPlan?.id ?? undefined} onValueChange={onAssign} disabled={!quota || assign.isPending}>
          <SelectTrigger className="h-8 w-36 text-xs" aria-label="Plan">
            <SelectValue placeholder="Plan" />
          </SelectTrigger>
          <SelectContent>
            {plans.data?.map((p) => (
              <SelectItem key={p.id} value={p.id} className="text-xs">{p.name}</SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      {loading ? (
        <div className="space-y-3">
          {Array.from({ length: 3 }).map((_, i) => <div key={i} className="h-10 animate-pulse rounded-md bg-muted/30" />)}
        </div>
      ) : error ? (
        <ErrorPanel err={error} />
      ) : !quota ? null : (
        <>
          {budget ? (
            <BudgetMeter limit={budget} forecast={forecast.data} />
          ) : (
            <p className="mb-4 rounded-lg bg-muted/30 px-3 py-2.5 text-xs text-muted-foreground">No monthly spend limit on this plan.</p>
          )}

          {others.length > 0 && (
            <ul className="mt-4 space-y-3 border-t border-border/60 pt-4">
              {others.map((l) => (
                <LimitRow key={`${l.metric}.${l.window}`} limit={l} />
              ))}
            </ul>
          )}

          <AlertDialog>
            <AlertDialogTrigger asChild>
              <Button variant="outline" size="sm" className="mt-4 h-8 w-full gap-1.5 text-xs" disabled={reset.isPending}>
                <RotateCcw className="h-3.5 w-3.5" />
                {reset.isPending ? "Resetting…" : "Reset counters"}
              </Button>
            </AlertDialogTrigger>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>Reset this user's counters?</AlertDialogTitle>
                <AlertDialogDescription>
                  Every counter of the current period goes back to zero and a block is lifted, so the user gets their full plan again right away. The wallet is not touched.
                </AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>Cancel</AlertDialogCancel>
                <AlertDialogAction onClick={onReset}>Reset counters</AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        </>
      )}
    </section>
  );
}

function BudgetMeter({ limit, forecast }: { limit: Limit; forecast: ReturnType<typeof useUsageForecast>["data"] }) {
  const spent = limit.used;
  const pct = Math.min(100, (spent / limit.limit) * 100);
  const daily = forecast?.daily_avg_cost_usd ?? 0;
  const daysLeft = forecast?.days_remaining_in_month ?? 0;
  const projected = spent + daily * daysLeft;
  const daysToLimit = daily > 0 ? Math.max(0, (limit.limit - spent) / daily) : Infinity;
  const over = spent >= limit.limit;
  const willExceed = !over && Number.isFinite(daysToLimit) && daysToLimit < daysLeft;
  const tone = over ? "bg-destructive" : willExceed ? "bg-warning" : "bg-primary";
  const status = over
    ? { label: "Over budget", cls: "text-destructive" }
    : willExceed
      ? { label: `Limit in ${Math.max(1, Math.ceil(daysToLimit))} d`, cls: "text-warning" }
      : { label: "On track", cls: "text-success" };

  return (
    <div>
      <div className="flex items-baseline justify-between gap-2">
        <div className="text-xs text-muted-foreground">Spend this month</div>
        <div className={cn("text-xs font-medium", status.cls)}>{status.label}</div>
      </div>
      <div className="mt-1 flex items-baseline gap-1.5">
        <span className="text-2xl font-semibold tabular-nums text-foreground">{usd(spent)}</span>
        <span className="text-sm text-muted-foreground tabular-nums">of {usd(limit.limit)}</span>
      </div>
      <div className="mt-2.5 h-2 w-full overflow-hidden rounded-full bg-muted">
        <div className={cn("h-full rounded-full transition-all", tone)} style={{ width: `${Math.max(pct, spent > 0 ? 1.5 : 0)}%` }} />
      </div>
      <div className="mt-2 flex justify-between text-xs text-muted-foreground tabular-nums">
        <span>{pct < 1 && spent > 0 ? "<1" : pct.toFixed(0)}% used</span>
        {forecast && daily > 0 ? <span>About {usd(projected)} by month end</span> : <span>{daysLeft} d left</span>}
      </div>
    </div>
  );
}

function LimitRow({ limit }: { limit: Limit }) {
  const pct = Math.min(100, (limit.used / limit.limit) * 100);
  const tone = pct >= 100 ? "bg-destructive" : pct >= 80 ? "bg-warning" : "bg-primary/70";
  return (
    <li>
      <div className="flex items-baseline justify-between gap-2 text-xs">
        <span className="text-muted-foreground">
          {METRIC_LABEL[limit.metric] ?? limit.metric} {WINDOW_LABEL[limit.window] ?? limit.window}
        </span>
        <span className="tabular-nums">
          <span className="font-medium text-foreground">{counterValue(limit.metric, limit.used)}</span>
          <span className="text-muted-foreground"> / {counterValue(limit.metric, limit.limit)}</span>
        </span>
      </div>
      <div className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-muted">
        <div className={cn("h-full rounded-full", tone)} style={{ width: `${Math.max(pct, limit.used > 0 ? 1.5 : 0)}%` }} />
      </div>
    </li>
  );
}

function WalletCard({ userId, quota, loading }: { userId: string; quota: UserQuotaView | undefined; loading: boolean }) {
  const credit = useCreditUserWallet(userId);
  const [amount, setAmount] = useState("");
  const balance = quota?.overage_balance_usd ?? 0;
  const granted = quota?.overage_granted_total_usd ?? 0;
  const used = Math.max(0, granted - balance);
  const leftPct = granted > 0 ? (balance / granted) * 100 : 0;

  const submit = async (mode: "add" | "set") => {
    const n = parseFloat(amount);
    if (!Number.isFinite(n) || n < 0 || (mode === "add" && n === 0)) {
      toast({ title: "Enter an amount in USD", variant: "destructive" });
      return;
    }
    try {
      const res = await credit.mutateAsync({ amount_usd: n, mode });
      setAmount("");
      toast({ title: mode === "set" ? `Wallet set to ${usd(res.balance_usd)}` : `Wallet topped up to ${usd(res.balance_usd)}` });
    } catch (e) {
      toast({ title: "The wallet was not changed", description: errMsg(e), variant: "destructive" });
    }
  };

  return (
    <section className="surface rounded-xl p-4">
      <div className="mb-3">
        <h2 className="text-sm font-medium text-foreground">Wallet</h2>
        <p className="text-xs text-muted-foreground">Spent once the plan's limits are reached. What is left carries over.</p>
      </div>
      {loading && !quota ? (
        <div className="h-24 animate-pulse rounded-md bg-muted/30" />
      ) : (
        <>
          <div className="flex items-baseline gap-1.5">
            <span className={cn("text-2xl font-semibold tabular-nums", balance > 0 ? "text-foreground" : "text-muted-foreground")}>{usd(balance)}</span>
            <span className="text-sm text-muted-foreground">left</span>
          </div>
          <div className="mt-2.5 h-2 w-full overflow-hidden rounded-full bg-muted">
            <div className="h-full rounded-full bg-success/80" style={{ width: `${leftPct}%` }} />
          </div>
          <div className="mt-2 flex justify-between text-xs text-muted-foreground tabular-nums">
            <span>{usd(used)} used</span>
            <span>{usd(granted)} added in total</span>
          </div>
          <form
            className="mt-4 flex items-center gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              submit("add");
            }}
          >
            <div className="relative flex-1">
              <span className="pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-xs text-muted-foreground">$</span>
              <Input
                type="number"
                min={0}
                step="0.01"
                inputMode="decimal"
                placeholder="10.00"
                aria-label="Amount in USD"
                value={amount}
                onChange={(e) => setAmount(e.target.value)}
                className="h-8 pl-5 text-xs tabular-nums"
              />
            </div>
            <Button type="submit" size="sm" className="h-8 text-xs" disabled={credit.isPending || !amount}>Add</Button>
            <Button type="button" variant="outline" size="sm" className="h-8 text-xs" disabled={credit.isPending || !amount} onClick={() => submit("set")}>Set</Button>
          </form>
        </>
      )}
    </section>
  );
}

function AppsCard({ userId, span, periodLabel }: { userId: string; span: ReturnType<typeof usePeriod>["period"]["span"]; periodLabel: string }) {
  const apps = useUsageUserApps(userId, span, 50);
  const now = useNow(30_000);
  const rows = apps.data?.apps ?? [];
  const top = rows.reduce((m, a) => Math.max(m, a.cost_usd ?? 0), 0);
  return (
    <section className="surface flex flex-col rounded-xl p-4 lg:col-span-2">
      <div className="mb-3">
        <h2 className="text-sm font-medium text-foreground">Apps</h2>
        <p className="text-xs text-muted-foreground">Where their spend went, {periodLabel}</p>
      </div>
      {apps.isLoading ? (
        <div className="space-y-2">{Array.from({ length: 3 }).map((_, i) => <div key={i} className="h-8 animate-pulse rounded-md bg-muted/30" />)}</div>
      ) : apps.error ? (
        <p className="py-6 text-center text-xs text-destructive">The apps could not be loaded.</p>
      ) : rows.length === 0 ? (
        <p className="py-8 text-center text-xs text-muted-foreground">No app activity in this period.</p>
      ) : (
        <Paged rows={rows} size={6}>
          {(pageRows) => (
            <TableScroll surface={false}>
              <table className="w-full text-sm">
                <thead>
                  <tr className="border-b border-border/60 text-left text-xs font-medium text-muted-foreground">
                    <th className="pb-2 font-medium">App</th>
                    <th className="pb-2 text-right font-medium">Spend</th>
                    <th className="pb-2 text-right font-medium">Requests</th>
                    <th className="pb-2 text-right font-medium">Tokens</th>
                    <th className="pb-2 text-right font-medium">Sessions</th>
                    <th className="pb-2 text-right font-medium">Last active</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border/40">
                  {pageRows.map((a) => (
                    <tr key={a.app_id} className="transition-colors hover:bg-muted/25">
                      <td className="py-2.5 pr-3">
                        <Link to={`/apps/${encodeURIComponent(a.app_id)}?user_id=${encodeURIComponent(userId)}`} className="font-medium text-foreground hover:text-primary">
                          {a.app_id}
                        </Link>
                      </td>
                      <td className="py-2.5 text-right">
                        <div className="tabular-nums text-foreground">{usd(a.cost_usd ?? 0)}</div>
                        <div className="ml-auto mt-1 h-1 w-16 overflow-hidden rounded-full bg-muted">
                          <div className="h-full rounded-full bg-primary/70" style={{ width: `${top > 0 ? ((a.cost_usd ?? 0) / top) * 100 : 0}%` }} />
                        </div>
                      </td>
                      <td className="py-2.5 text-right tabular-nums text-muted-foreground">{(a.requests ?? 0).toLocaleString()}</td>
                      <td className="py-2.5 text-right tabular-nums text-muted-foreground">{count(a.tokens_total ?? 0)}</td>
                      <td className="py-2.5 text-right tabular-nums text-muted-foreground">{(a.sessions ?? 0).toLocaleString()}</td>
                      <td className="py-2.5 text-right text-muted-foreground" title={a.last_seen_at ? new Date(a.last_seen_at).toLocaleString() : undefined}>{ago(now, a.last_seen_at)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableScroll>
          )}
        </Paged>
      )}
    </section>
  );
}

function ErrorPanel({ err }: { err: unknown }) {
  return (
    <div className="mb-5 rounded-xl border border-destructive/40 bg-destructive/5 px-4 py-3 text-sm text-destructive">
      {errMsg(err)}
    </div>
  );
}
