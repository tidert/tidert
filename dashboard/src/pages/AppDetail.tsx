import { useMemo, useState } from "react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import {
  Area,
  CartesianGrid,
  ComposedChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import {
  ArrowLeft,
  Bot,
  Gauge,
  MessagesSquare,
  Table2,
  X,
} from "lucide-react";
import { Paged } from "@/components/admin/Paged";
import { PageContainer, SectionHeader, StatCard } from "@/components/admin/Primitives";
import { UserCell } from "@/components/admin/UserCell";
import {
  AreaFill,
  SERIES,
  dayLabel,
  grid,
  lineCursor,
  makeTip,
  margin,
  usdTick,
  xAxis,
  yAxis,
} from "@/components/charts/kit";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { TableScroll } from "@/components/ui/table-scroll";
import {
  errorLabel,
  useUsageAppAgents,
  useUsageAppUsers,
  useUsageByApp,
  useUsageConversations,
  useUsagePivot,
  useUsageRequestsAdmin,
  type UsageAppAgentRow,
  type UsageAppRow,
  type UsageAppUserRow,
} from "@/lib/api/usage";
import { count, usd } from "@/lib/spend";
import { cn } from "@/lib/utils";
import { AppTagDialog } from "./AppsList";

type AppChartMetric = "cost_usd" | "requests" | "tokens_total";

const AGGREGATOR_PREFIXES = new Set([
  "openrouter",
  "together",
  "fireworks",
  "groq",
  "cerebras",
  "cloudflare",
  "deepinfra",
]);

export function resolveModelCreator(
  rawModel: string | null | undefined,
  fallbackProvider?: string | null,
): { vendor: string; slug: string } {
  const raw = (rawModel ?? "").trim();
  if (!raw) {
    return { vendor: fallbackProvider?.trim() || "Custom", slug: "-" };
  }

  let cleaned = raw;
  const firstSlash = cleaned.indexOf("/");
  if (firstSlash > 0) {
    const lead = cleaned.slice(0, firstSlash).toLowerCase();
    if (AGGREGATOR_PREFIXES.has(lead)) {
      cleaned = cleaned.slice(firstSlash + 1);
    }
  }

  const lower = cleaned.toLowerCase();
  const slash = cleaned.indexOf("/");
  const slug = slash > 0 ? cleaned.slice(slash + 1) : cleaned;
  const org = slash > 0 ? cleaned.slice(0, slash).toLowerCase() : "";

  if (lower.includes("claude") || org === "anthropic") return { vendor: "Anthropic", slug };
  if (
    org === "openai" ||
    lower.includes("gpt-") ||
    /^o[134](-|$)/.test(slug.toLowerCase()) ||
    lower.includes("text-embedding") ||
    lower.includes("whisper")
  ) {
    return { vendor: "OpenAI", slug };
  }
  if (lower.includes("gemini") || lower.includes("gemma") || org === "google" || org === "vertexai") {
    return { vendor: "Google", slug };
  }
  if (lower.includes("deepseek")) return { vendor: "DeepSeek", slug };
  if (lower.includes("qwen") || lower.includes("qwq") || org === "alibaba") {
    return { vendor: "Qwen", slug };
  }
  if (lower.includes("llama") || org === "meta" || org === "meta-llama") {
    return { vendor: "Meta", slug };
  }
  if (
    lower.includes("mistral") ||
    lower.includes("codestral") ||
    lower.includes("pixtral") ||
    lower.includes("ministral")
  ) {
    return { vendor: "Mistral", slug };
  }
  if (lower.includes("grok") || org === "xai" || org === "x-ai") return { vendor: "xAI", slug };
  if (lower.includes("glm") || lower.includes("zhipu") || org === "z-ai") {
    return { vendor: "Z.ai", slug };
  }
  if (lower.includes("kimi") || lower.includes("moonshot") || org === "moonshotai") {
    return { vendor: "Moonshot", slug };
  }
  if (lower.includes("minimax")) return { vendor: "MiniMax", slug };
  if (lower.includes("command-") || lower.includes("cohere") || lower.includes("aya-")) {
    return { vendor: "Cohere", slug };
  }
  if (lower.includes("sonar") || lower.includes("perplexity")) return { vendor: "Perplexity", slug };
  if (lower.includes("nemotron") || lower.includes("nvidia")) return { vendor: "Nvidia", slug };
  if (org === "amazon" || lower.includes("nova-") || org === "bedrock") {
    return { vendor: "Amazon", slug };
  }
  if (org === "microsoft" || org === "azure") return { vendor: "Microsoft", slug };

  if (org && !AGGREGATOR_PREFIXES.has(org)) {
    const formatted = org
      .split(/[-_]+/)
      .filter(Boolean)
      .map((p) => (p.length <= 2 ? p.toUpperCase() : p[0].toUpperCase() + p.slice(1)))
      .join(" ");
    return { vendor: formatted, slug };
  }

  if (fallbackProvider && !AGGREGATOR_PREFIXES.has(fallbackProvider.toLowerCase())) {
    const p = fallbackProvider.trim();
    return { vendor: p[0].toUpperCase() + p.slice(1), slug };
  }

  return { vendor: "Custom", slug };
}

export function computeTokensPerSecond(
  completionTokens: number | null | undefined,
  latencyMs: number | null | undefined,
): number | null {
  if (!completionTokens || completionTokens <= 0 || !latencyMs || latencyMs <= 0) {
    return null;
  }
  const tps = completionTokens / (latencyMs / 1000);
  return Number.isFinite(tps) && tps > 0 ? tps : null;
}

export function formatTokensPerSecond(
  completionTokens: number | null | undefined,
  latencyMs: number | null | undefined,
): string {
  const tps = computeTokensPerSecond(completionTokens, latencyMs);
  if (tps === null) return "-";
  return tps >= 100 ? `${Math.round(tps)} tok/s` : `${tps.toFixed(1)} tok/s`;
}

/**
 * Application detail cockpit. Combines:
 *   - 6 headline KPIs (spend, requests, tokens, cache share, latency + tok/s, success rate)
 *   - daily activity chart (spend / requests / tokens) + ranked models used
 *   - top users and (when present) TideRT agents & multi-turn session depth
 *   - recent request stream for this application
 */
export default function AppDetail() {
  const { appId = "" } = useParams<{ appId: string }>();
  const [search, setSearch] = useSearchParams();
  const filterUserId = search.get("user_id") || undefined;
  const [days, setDays] = useState<number>(30);
  const [chartMetric, setChartMetric] = useState<AppChartMetric>("cost_usd");

  const allApps = useUsageByApp(days, 200, filterUserId);
  const thisApp = useMemo<UsageAppRow | undefined>(
    () => allApps.data?.apps.find((a) => a.app_id === appId),
    [allApps.data, appId],
  );

  // Single indexed pivot call feeds BOTH the daily chart and the models breakdown.
  const pivotQ = useUsagePivot({
    row: "model",
    col: "day",
    value: chartMetric,
    days,
    maxRows: 12,
    maxCols: Math.min(days + 2, 92),
    userId: filterUserId,
    appId,
  });

  const requestsQ = useUsageRequestsAdmin({
    limit: 25,
    days,
    userId: filterUserId,
    appId,
  });

  const usersQ = useUsageAppUsers(appId, days, 50);
  const agentsQ = useUsageAppAgents(appId, days, 50, filterUserId);
  const convQ = useUsageConversations(days, appId, filterUserId);

  const recentItems = useMemo(() => requestsQ.data?.items ?? [], [requestsQ.data?.items]);

  const avgRecentTps = useMemo(() => {
    let sum = 0;
    let n = 0;
    for (const ev of recentItems) {
      const tps = computeTokensPerSecond(ev.completion_tokens, ev.latency_ms);
      if (tps !== null) {
        sum += tps;
        n += 1;
      }
    }
    return n > 0 ? sum / n : null;
  }, [recentItems]);

  const dailySeries = useMemo(() => {
    const p = pivotQ.data;
    if (!p) return [];
    return [...p.col_keys]
      .filter((k) => k !== "__other__" && k !== "unknown")
      .sort((a, b) => a.localeCompare(b))
      .map((day) => ({
        date: day,
        value: Number(p.col_totals[day] ?? 0),
      }));
  }, [pivotQ.data]);

  const modelBreakdown = useMemo(() => {
    const p = pivotQ.data;
    if (!p) return [];
    const rows = p.row_keys
      .filter((k) => k !== "__other__")
      .map((modelId) => {
        const val = Number(p.row_totals[modelId] ?? 0);
        const info = resolveModelCreator(modelId);
        return {
          modelId,
          vendor: info.vendor,
          slug: info.slug,
          value: val,
        };
      })
      .filter((r) => r.value > 0)
      .sort((a, b) => b.value - a.value);
    const maxVal = rows[0]?.value ?? 0;
    const totalVal = rows.reduce((s, r) => s + r.value, 0);
    return rows.map((r) => ({
      ...r,
      pctOfMax: maxVal > 0 ? (r.value / maxVal) * 100 : 0,
      sharePct: totalVal > 0 ? (r.value / totalVal) * 100 : 0,
    }));
  }, [pivotQ.data]);

  const sum = requestsQ.data?.summary;
  const totalRequests = sum?.requests ?? thisApp?.requests ?? 0;
  const totalCostUsd = sum?.cost_usd ?? thisApp?.cost_usd ?? 0;
  const promptTokens = sum?.prompt_tokens ?? thisApp?.tokens_input ?? 0;
  const completionTokens = sum?.completion_tokens ?? thisApp?.tokens_output ?? 0;
  const cacheReadTokens = sum?.cache_read_tokens ?? 0;
  const totalTokens =
    thisApp?.tokens_total ?? promptTokens + completionTokens + cacheReadTokens;
  const avgLatencyMs = sum?.avg_latency_ms ?? thisApp?.avg_latency_ms ?? 0;
  const errorsCount = sum?.errors ?? 0;
  const distinctModels = sum?.distinct_models ?? modelBreakdown.length;
  const distinctUsers = thisApp?.users ?? sum?.distinct_users ?? 0;
  const successRatePct =
    totalRequests > 0 ? ((totalRequests - errorsCount) / totalRequests) * 100 : 100;
  const cacheSharePct =
    promptTokens + cacheReadTokens > 0
      ? (cacheReadTokens / (promptTokens + cacheReadTokens)) * 100
      : 0;

  const formatMetricValue = (v: number) => {
    if (chartMetric === "cost_usd") return usd(v);
    if (chartMetric === "tokens_total") return count(v);
    return Math.round(v).toLocaleString();
  };

  const formatAxisValue = (v: number) => {
    if (chartMetric === "cost_usd") return usdTick(v);
    return count(v);
  };

  const ChartTooltip = useMemo(
    () =>
      makeTip({
        title: (d) => dayLabel(d),
        value: (v) => formatMetricValue(v),
        name: () =>
          chartMetric === "cost_usd"
            ? "Spend"
            : chartMetric === "requests"
              ? "Requests"
              : "Tokens",
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [chartMetric],
  );

  const hasAgents =
    (agentsQ.data?.agents?.length ?? 0) > 0 || (thisApp?.agents ?? 0) > 0;
  const hasConversations = (convQ.data?.total_sessions ?? 0) > 0;
  const hasUsers = (usersQ.data?.users?.length ?? 0) > 0;

  const descriptionText = filterUserId
    ? `Scoped to user ${filterUserId.slice(0, 14)}`
    : thisApp?.last_seen_at
      ? `Last active ${formatTimestamp(thisApp.last_seen_at)} · ${distinctUsers} user${distinctUsers === 1 ? "" : "s"}`
      : "Application telemetry scoped via X-Runtime-App-Id, X-App-Id, or X-Title.";

  const clearUserFilter = () => {
    const next = new URLSearchParams(search);
    next.delete("user_id");
    setSearch(next, { replace: true });
  };

  return (
    <PageContainer>
      <div className="mb-3 flex items-center gap-3">
        <Link
          to="/apps"
          className="inline-flex items-center gap-1.5 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground"
        >
          <ArrowLeft className="h-3.5 w-3.5" />
          <span>Applications</span>
        </Link>
        {filterUserId ? (
          <Badge variant="secondary" className="gap-1.5 font-mono text-xs">
            <span>user: {filterUserId.slice(0, 12)}</span>
            <button
              type="button"
              aria-label="Clear user filter"
              onClick={clearUserFilter}
              className="rounded p-0.5 hover:bg-muted"
            >
              <X className="h-3 w-3" />
            </button>
          </Badge>
        ) : null}
      </div>

      <SectionHeader
        docs="monitor#apps"
        title={appId}
        description={descriptionText}
        action={
          <div className="flex flex-wrap items-center gap-2">
            <AppTagDialog appName={appId} triggerLabel="Tag code" />
            <Button asChild variant="outline" size="sm" className="h-8 gap-1.5 text-xs">
              <Link to={`/usage?tab=pivot&app=${encodeURIComponent(appId)}`}>
                <Table2 className="h-3.5 w-3.5" />
                <span>Open in Pivot</span>
              </Link>
            </Button>
            <Select value={String(days)} onValueChange={(v) => setDays(Number(v))}>
              <SelectTrigger className="h-8 w-32 text-xs">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="1">1 day</SelectItem>
                <SelectItem value="7">7 days</SelectItem>
                <SelectItem value="30">30 days</SelectItem>
                <SelectItem value="90">90 days</SelectItem>
              </SelectContent>
            </Select>
          </div>
        }
      />

      {/* 6 uniform KPI cards */}
      <div className="mb-5 grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-6">
        <StatCard
          compact
          label="Spend"
          value={usd(totalCostUsd)}
          hint={
            totalRequests > 0
              ? `${usd(totalCostUsd / totalRequests)} / call`
              : `Last ${days} days`
          }
          accent="primary"
        />
        <StatCard
          compact
          label="Requests"
          value={totalRequests.toLocaleString()}
          hint={
            distinctModels > 0
              ? `${distinctModels} model${distinctModels > 1 ? "s" : ""} used`
              : `Last ${days} days`
          }
        />
        <StatCard
          compact
          label="Tokens"
          value={count(totalTokens)}
          hint={`${count(promptTokens)} in / ${count(completionTokens)} out`}
        />
        <StatCard
          compact
          label="From cache"
          value={`${Math.round(cacheSharePct)}%`}
          hint={`${count(cacheReadTokens)} cached tokens`}
          accent={cacheSharePct >= 40 ? "accent" : undefined}
        />
        <StatCard
          compact
          label="Avg latency"
          value={formatLatency(avgLatencyMs)}
          hint={
            avgRecentTps !== null
              ? `${avgRecentTps >= 100 ? Math.round(avgRecentTps) : avgRecentTps.toFixed(1)} tok/s avg`
              : "per call"
          }
        />
        <StatCard
          compact
          label="Success rate"
          value={
            totalRequests > 0
              ? `${successRatePct.toFixed(successRatePct === 100 ? 0 : 1)}%`
              : "-"
          }
          hint={`${errorsCount} failed · ${distinctUsers} user${distinctUsers === 1 ? "" : "s"}`}
          accent={errorsCount > 0 ? "destructive" : undefined}
        />
      </div>

      {/* Daily activity chart + Model mix */}
      <div className="mb-5 grid gap-4 lg:grid-cols-3">
        <section className="surface flex flex-col rounded-xl border border-border/60 bg-card p-4 lg:col-span-2">
          <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
            <div>
              <h2 className="text-sm font-medium text-foreground">Daily activity</h2>
              <p className="text-xs text-muted-foreground">
                Last {days} day{days !== 1 ? "s" : ""} for {appId}
              </p>
            </div>
            <div
              role="group"
              aria-label="Chart metric"
              className="inline-flex rounded-lg border border-border/70 bg-muted/30 p-0.5 text-xs"
            >
              {(
                [
                  { id: "cost_usd", label: "Spend" },
                  { id: "requests", label: "Requests" },
                  { id: "tokens_total", label: "Tokens" },
                ] as const
              ).map((m) => (
                <button
                  key={m.id}
                  type="button"
                  onClick={() => setChartMetric(m.id)}
                  className={cn(
                    "rounded-md px-2.5 py-1 font-medium transition-colors",
                    chartMetric === m.id
                      ? "bg-card text-foreground shadow-sm"
                      : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  {m.label}
                </button>
              ))}
            </div>
          </div>

          <div className="h-64 w-full">
            {pivotQ.isLoading ? (
              <div className="h-full animate-pulse rounded-lg bg-muted/30" />
            ) : dailySeries.length > 0 ? (
              <ResponsiveContainer width="100%" height="100%">
                <ComposedChart data={dailySeries} margin={margin}>
                  <AreaFill id="appDailyFill" color={SERIES[0]} />
                  <CartesianGrid {...grid} />
                  <XAxis
                    dataKey="date"
                    {...xAxis}
                    tickFormatter={dayLabel}
                    interval="preserveStartEnd"
                    minTickGap={28}
                  />
                  <YAxis {...yAxis} width={54} tickFormatter={formatAxisValue} />
                  <Tooltip cursor={lineCursor} content={<ChartTooltip />} />
                  <Area
                    type="monotone"
                    dataKey="value"
                    stroke={SERIES[0]}
                    strokeWidth={2}
                    fill="url(#appDailyFill)"
                    activeDot={{ r: 4, strokeWidth: 2, stroke: "hsl(var(--card))" }}
                    isAnimationActive={false}
                  />
                </ComposedChart>
              </ResponsiveContainer>
            ) : (
              <div className="flex h-full items-center justify-center text-xs text-muted-foreground">
                No activity in this window.
              </div>
            )}
          </div>
        </section>

        <section className="surface flex flex-col justify-between rounded-xl border border-border/60 bg-card p-4">
          <div>
            <div className="mb-3">
              <h2 className="text-sm font-medium text-foreground">Models used</h2>
              <p className="text-xs text-muted-foreground">
                {chartMetric === "cost_usd"
                  ? "Ranked by spend"
                  : chartMetric === "requests"
                    ? "Ranked by requests"
                    : "Ranked by tokens"}
              </p>
            </div>

            {pivotQ.isLoading ? (
              <div className="space-y-2.5">
                {Array.from({ length: 4 }).map((_, i) => (
                  <div key={i} className="h-9 animate-pulse rounded-md bg-muted/30" />
                ))}
              </div>
            ) : modelBreakdown.length > 0 ? (
              <ul className="space-y-3">
                {modelBreakdown.slice(0, 6).map((m) => (
                  <li key={m.modelId}>
                    <div className="flex items-center justify-between gap-2 text-xs">
                      <div className="min-w-0">
                        <div className="truncate font-mono text-xs font-medium text-foreground" title={m.modelId}>
                          {m.slug}
                        </div>
                        <div className="text-[11px] text-muted-foreground">{m.vendor}</div>
                      </div>
                      <div className="shrink-0 text-right font-mono tabular-nums">
                        <div className="font-medium text-foreground">
                          {formatMetricValue(m.value)}
                        </div>
                        <div className="text-[10.5px] text-muted-foreground">
                          {m.sharePct.toFixed(0)}%
                        </div>
                      </div>
                    </div>
                    <div className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-muted">
                      <div
                        className="h-full rounded-full"
                        style={{
                          width: `${m.pctOfMax}%`,
                          background: SERIES[0],
                        }}
                      />
                    </div>
                  </li>
                ))}
              </ul>
            ) : (
              <p className="py-10 text-center text-xs text-muted-foreground">
                No models recorded in this window.
              </p>
            )}
          </div>
        </section>
      </div>

      {/* Top users and (when active) Top agents */}
      {(hasUsers || hasAgents) && (
        <div className={cn("mb-5 grid gap-4", hasUsers && hasAgents ? "lg:grid-cols-2" : "lg:grid-cols-1")}>
          {hasUsers && (
            <section className="surface rounded-xl border border-border/60 bg-card p-4">
              <header className="mb-3">
                <h2 className="text-sm font-medium text-foreground">Top users</h2>
                <p className="text-xs text-muted-foreground">
                  Who consumes this application's budget.
                </p>
              </header>
              <UsersTable
                rows={usersQ.data!.users}
                activeUserId={filterUserId}
                onScopeUser={(uid) => {
                  const next = new URLSearchParams(search);
                  if (filterUserId === uid) next.delete("user_id");
                  else next.set("user_id", uid);
                  setSearch(next, { replace: true });
                }}
              />
            </section>
          )}

          {hasAgents && (
            <section className="surface rounded-xl border border-border/60 bg-card p-4">
              <header className="mb-3">
                <h2 className="text-sm font-medium text-foreground">
                  Top agents {filterUserId ? "(scoped user)" : ""}
                </h2>
                <p className="text-xs text-muted-foreground">
                  Agents and sub-agents dispatched on this application, sorted by spend.
                </p>
              </header>
              {agentsQ.data?.agents?.length ? (
                <AgentsTable rows={agentsQ.data.agents} />
              ) : (
                <p className="py-6 text-xs text-muted-foreground">No agent calls in this window.</p>
              )}
            </section>
          )}
        </div>
      )}

      {/* Multi-turn conversation depth - shown only when sessions actually exist */}
      {hasConversations && convQ.data && (
        <section className="surface mb-5 rounded-xl border border-border/60 bg-card p-4">
          <header className="mb-3">
            <h2 className="flex items-center gap-1.5 text-sm font-medium text-foreground">
              <MessagesSquare className="h-4 w-4 text-muted-foreground" />
              <span>Conversation depth</span>
            </h2>
            <p className="text-xs text-muted-foreground">
              Turns per session distribution. Spots runaway loops (very high max) and healthy multi-turn flows.
            </p>
          </header>
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-6">
            <DepthStat label="Sessions" value={convQ.data.total_sessions.toLocaleString()} />
            <DepthStat
              label="Single-turn"
              value={`${convQ.data.single_event_sessions} (${((convQ.data.single_event_sessions / convQ.data.total_sessions) * 100).toFixed(0)}%)`}
            />
            <DepthStat label="Avg turns" value={convQ.data.avg_events_per_session.toFixed(2)} />
            <DepthStat label="Median" value={String(convQ.data.median_events_per_session)} />
            <DepthStat label="p95" value={String(convQ.data.p95_events_per_session)} />
            <DepthStat
              label="Max"
              value={String(convQ.data.max_events_per_session)}
              warn={convQ.data.max_events_per_session > 50}
            />
          </div>
        </section>
      )}

      {/* Recent requests for this application */}
      <section className="surface overflow-hidden rounded-xl border border-border/60 bg-card p-4">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <div>
            <h2 className="text-sm font-medium text-foreground">Recent requests</h2>
            <p className="text-xs text-muted-foreground">
              Latest calls attributed to {appId} with model creator, throughput, latency, and cost.
            </p>
          </div>
        </div>

        {requestsQ.isLoading && !requestsQ.data ? (
          <div className="space-y-2">
            {Array.from({ length: 5 }).map((_, i) => (
              <div key={i} className="h-8 animate-pulse rounded-md bg-muted/30" />
            ))}
          </div>
        ) : recentItems.length > 0 ? (
          <Paged rows={recentItems} size={10}>
            {(pageRows) => (
              <TableScroll surface={false}>
                <table className="w-full min-w-[940px] text-sm">
                  <thead>
                    <tr className="border-b border-border/40 text-left text-xs font-medium text-muted-foreground">
                      <th className="px-3 pb-2.5 font-medium">Time</th>
                      <th className="px-3 pb-2.5 font-medium">User</th>
                      <th className="px-3 pb-2.5 font-medium">Provider</th>
                      <th className="px-3 pb-2.5 font-medium">Model</th>
                      <th className="px-3 pb-2.5 font-medium">Session / Agent</th>
                      <th className="px-3 pb-2.5 text-right font-medium">Tokens in / out</th>
                      <th className="px-3 pb-2.5 text-right font-medium">Speed</th>
                      <th className="px-3 pb-2.5 text-right font-medium">Latency</th>
                      <th className="px-3 pb-2.5 text-right font-medium">Cost</th>
                      <th className="px-3 pb-2.5 text-right font-medium">Status</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-border/20 text-[13px]">
                    {pageRows.map((ev) => {
                      const info = resolveModelCreator(ev.model, ev.provider);
                      const speedLabel = formatTokensPerSecond(
                        ev.completion_tokens,
                        ev.latency_ms,
                      );
                      const err = errorLabel(ev);

                      return (
                        <tr key={ev.id} className="transition-colors hover:bg-muted/25">
                          <td className="whitespace-nowrap px-3 py-2.5 font-mono text-xs tabular-nums text-muted-foreground">
                            {formatTimestamp(ev.created_at)}
                          </td>

                          <td className="max-w-[160px] truncate px-3 py-2.5 text-xs">
                            <UserCell user_id={ev.user_id} />
                          </td>

                          <td className="whitespace-nowrap px-3 py-2.5 text-xs font-medium text-foreground">
                            {info.vendor}
                          </td>

                          <td className="max-w-[200px] truncate px-3 py-2.5 font-mono text-xs text-foreground" title={ev.model}>
                            {info.slug}
                          </td>

                          <td className="max-w-[170px] truncate px-3 py-2.5 font-mono text-xs text-muted-foreground">
                            {ev.session_id ? (
                              <Link
                                to={`/sessions/${encodeURIComponent(ev.session_id)}`}
                                className="text-primary hover:underline"
                              >
                                {ev.session_id}
                              </Link>
                            ) : ev.agent_id ? (
                              <span>{ev.agent_id}</span>
                            ) : (
                              "-"
                            )}
                          </td>

                          <td className="whitespace-nowrap px-3 py-2.5 text-right font-mono text-xs tabular-nums">
                            <div>
                              {ev.prompt_tokens.toLocaleString()} / {ev.completion_tokens.toLocaleString()}
                            </div>
                            {ev.cache_read_tokens > 0 ? (
                              <div className="text-[10.5px] text-primary/80">
                                cache {count(ev.cache_read_tokens)}
                              </div>
                            ) : null}
                          </td>

                          <td className="whitespace-nowrap px-3 py-2.5 text-right font-mono text-xs tabular-nums">
                            {speedLabel !== "-" ? (
                              <span className="inline-flex items-center justify-end gap-1 text-foreground">
                                <Gauge className="h-3 w-3 text-muted-foreground/70" />
                                <span>{speedLabel}</span>
                              </span>
                            ) : (
                              <span className="text-muted-foreground">-</span>
                            )}
                          </td>

                          <td className="whitespace-nowrap px-3 py-2.5 text-right font-mono text-xs tabular-nums text-muted-foreground">
                            {formatLatency(ev.latency_ms)}
                          </td>

                          <td className="whitespace-nowrap px-3 py-2.5 text-right font-mono text-xs tabular-nums text-foreground">
                            {usd(ev.cost_usd)}
                          </td>

                          <td className="whitespace-nowrap px-3 py-2.5 text-right">
                            {err ? (
                              <Badge
                                variant="destructive"
                                className="font-mono text-[11px]"
                                title={err.detail || undefined}
                              >
                                {err.label}
                              </Badge>
                            ) : (
                              <Badge
                                variant="outline"
                                className="border-emerald-500/30 bg-emerald-500/10 font-mono text-[11px] text-emerald-600 dark:text-emerald-400"
                              >
                                200
                              </Badge>
                            )}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </TableScroll>
            )}
          </Paged>
        ) : (
          <div className="py-10 text-center text-xs text-muted-foreground">
            No requests recorded for this application in the selected window.
          </div>
        )}
      </section>
    </PageContainer>
  );
}

function UsersTable({
  rows,
  activeUserId,
  onScopeUser,
}: {
  rows: UsageAppUserRow[];
  activeUserId?: string;
  onScopeUser: (uid: string) => void;
}) {
  return (
    <Paged rows={rows} size={8}>
      {(pageRows) => (
        <TableScroll surface={false}>
          <table className="w-full text-sm">
            <thead>
              <tr className="border-b border-border/40 text-left text-xs font-medium text-muted-foreground">
                <th className="pb-2 font-medium">User</th>
                <th className="pb-2 text-right font-medium">Requests</th>
                <th className="pb-2 text-right font-medium">Tokens</th>
                <th className="pb-2 text-right font-medium">Spend</th>
                <th className="pb-2 text-right font-medium">Filter</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border/20 font-mono text-xs">
              {pageRows.map((u) => {
                const isScoped = activeUserId === u.user_id;
                return (
                  <tr key={u.user_id} className="hover:bg-muted/20">
                    <td className="py-2 font-sans">
                      <UserCell user_id={u.user_id} />
                    </td>
                    <td className="py-2 text-right tabular-nums">{u.requests.toLocaleString()}</td>
                    <td className="py-2 text-right tabular-nums">{count(u.tokens_total)}</td>
                    <td className="py-2 text-right tabular-nums">{usd(u.cost_usd)}</td>
                    <td className="py-2 text-right font-sans">
                      <button
                        type="button"
                        onClick={() => onScopeUser(u.user_id)}
                        className={cn(
                          "rounded px-2 py-0.5 text-[11px] font-medium transition-colors",
                          isScoped
                            ? "bg-primary text-primary-foreground"
                            : "text-muted-foreground hover:bg-muted hover:text-foreground",
                        )}
                      >
                        {isScoped ? "Scoped" : "Scope"}
                      </button>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableScroll>
      )}
    </Paged>
  );
}

function AgentsTable({ rows }: { rows: UsageAppAgentRow[] }) {
  return (
    <Paged rows={rows} size={8}>
      {(pageRows) => (
        <TableScroll surface={false}>
          <table className="w-full text-sm">
            <thead>
              <tr className="border-b border-border/40 text-left text-xs font-medium text-muted-foreground">
                <th className="pb-2 font-medium">Agent</th>
                <th className="pb-2 text-right font-medium">Requests</th>
                <th className="pb-2 text-right font-medium">Tokens</th>
                <th className="pb-2 text-right font-medium">Spend</th>
                <th className="pb-2 text-right font-medium">Avg latency</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border/20 font-mono text-xs">
              {pageRows.map((a) => (
                <tr key={a.agent_id} className="hover:bg-muted/20">
                  <td className="py-2">
                    <span className="inline-flex items-center gap-1.5 text-foreground">
                      <Bot className="h-3.5 w-3.5 text-muted-foreground" />
                      <span>{a.agent_id}</span>
                    </span>
                  </td>
                  <td className="py-2 text-right tabular-nums">{a.requests.toLocaleString()}</td>
                  <td className="py-2 text-right tabular-nums">{count(a.tokens_total)}</td>
                  <td className="py-2 text-right tabular-nums">{usd(a.cost_usd)}</td>
                  <td className="py-2 text-right tabular-nums text-muted-foreground">
                    {formatLatency(a.avg_latency_ms)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableScroll>
      )}
    </Paged>
  );
}

function DepthStat({
  label,
  value,
  warn,
}: {
  label: string;
  value: string;
  warn?: boolean;
}) {
  return (
    <div className="rounded-lg border border-border/50 bg-background/40 p-3">
      <div className="text-xs font-medium text-muted-foreground">{label}</div>
      <div className={cn("mt-1 font-mono text-base font-semibold tabular-nums", warn && "text-warning")}>
        {value}
      </div>
    </div>
  );
}

function formatLatency(ms: number | null | undefined): string {
  if (ms == null || ms <= 0) return "-";
  if (ms < 1000) return `${Math.round(ms)} ms`;
  return `${(ms / 1000).toFixed(2)} s`;
}

function formatTimestamp(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString("en-US", {
    month: "short",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  });
}
