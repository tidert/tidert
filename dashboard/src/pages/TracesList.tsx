import { useCallback, useEffect, useState, type MouseEvent } from "react";
import { TracePeek } from "@/components/traces/TracePeek";
import { Coins, Layers, Waypoints, Wrench } from "lucide-react";
import { GetStarted, CopyBlock } from "@/components/admin/GetStarted";
import { Link, useSearchParams } from "react-router-dom";
import { PageContainer, SectionHeader } from "@/components/admin/Primitives";
import { TableEmpty, TableError, TableLoading } from "@/components/admin/TableStates";
import { Button } from "@/components/ui/button";
import { Pager } from "@/components/admin/Pager";
import { SearchPicker } from "@/components/admin/SearchPicker";
import { TraceSearch, TraceSearchButton } from "@/components/traces/TraceSearch";
import { ToolsView } from "@/components/traces/ToolsView";
import { FailuresView } from "@/components/traces/FailuresView";
import { stateOf } from "@/lib/traces/failure-state";
import { FeedbackView } from "@/components/traces/FeedbackView";
import { useFeedbackSummary } from "@/lib/api/feedback";
import { useUsageByApp, useUsageSessionsList } from "@/lib/api/usage";
import { useUserDirectory } from "@/lib/api/auth";
import { TableScroll } from "@/components/ui/table-scroll";
import { tracesDisabled, useTraceFailures, useTraceStats, useTraces } from "@/lib/api/traces";
import { cn } from "@/lib/utils";
import { dur, usd } from "@/lib/traces/format";
import { PeriodControl } from "@/components/admin/PeriodControl";
import { PRESETS, periodParams, usePeriod, type PresetId } from "@/lib/period";

const VIEWS = [
  { value: "messages", label: "Messages" },
  { value: "tools", label: "Tools" },
  { value: "models", label: "Models" },
  { value: "failures", label: "Failures" },
  { value: "feedback", label: "Feedback" },
] as const;

/** The presets that fit in what the gateway keeps: a comparison needs the period before as well. */
function presetsKept(retentionDays: number | undefined): PresetId[] {
  const keptHours = retentionDays === 0 ? Infinity : (retentionDays && retentionDays > 0 ? retentionDays : 7) * 24;
  return PRESETS.filter((p) => (p.id === "all" ? keptHours === Infinity : p.hours <= keptHours)).map((p) => p.id);
}

/**
 * Every stored trace, newest first: one per user message, with its sub-agents,
 * tools and model calls. Empty unless the gateway runs with TIDE_GATEWAY_TRACES.
 */
export default function TracesList() {
  const [params, setParams] = useSearchParams();
  const appId = params.get("app_id") ?? "";
  const sessionId = params.get("session_id") ?? "";
  const userId = params.get("user_id") ?? "";
  const errorsOnly = params.get("errors") === "true";
  const control = usePeriod("24h");
  const period = control.period;
  const [cursors, setCursors] = useState<string[]>([""]);
  const periodKey = periodParams(period);
  useEffect(() => setCursors([""]), [periodKey]);
  const search = {
    tool: params.get("tool") ?? undefined,
    toolFailed: params.get("tool_failed") === "true",
    model: params.get("model") ?? undefined,
    errorText: params.get("error") ?? undefined,
    minCostUsd: Number(params.get("min_cost")) || undefined,
    minDurationMs: Number(params.get("min_duration_ms")) || undefined,
  };
  const q = useTraces({ appId, sessionId, userId, errorsOnly, span: period.span, ...search }, cursors[cursors.length - 1] || undefined);
  const apps = useUsageByApp(period.span, 200);
  const sessions = useUsageSessionsList(period.span, 200, userId || undefined, appId || undefined);
  const users = useUserDirectory();
  const appOptions = (apps.data?.apps ?? []).map((a) => ({ value: a.app_id, label: a.app_id }));
  const userOptions = Array.from(users.data?.entries() ?? [])
    .map(([id, u]) => ({ value: id, label: u.email || u.display_name || id }))
    .sort((a, b) => a.label.localeCompare(b.label));
  const [searchOpen, setSearchOpen] = useState(() => ["tool", "model", "error", "min_cost", "min_duration_ms"].some((k) => params.get(k)));
  const view = (params.get("view") ?? "messages") as "messages" | "tools" | "models" | "failures" | "feedback";
  const toolStats = useTraceStats(period.span);
  const failingTools = (toolStats.data?.tools ?? []).filter((t) => t.errors > 0).length;
  const failures = useTraceFailures(period.span, appId || undefined);
  const openCauses = (failures.data?.causes ?? []).filter((c) => stateOf(c) === "open");
  const failedSteps = openCauses.filter((c) => c.kind !== "reported").reduce((n, c) => n + c.count, 0);
  const reportedProblems = openCauses.filter((c) => c.kind === "reported").reduce((n, c) => n + c.count, 0);
  const toReview = useFeedbackSummary(period.span).data?.summary.to_review ?? 0;
  const pick = (k: string, v: string, clears: string[] = []) => {
    const next = new URLSearchParams(params);
    if (v) next.set(k, v);
    else next.delete(k);
    for (const c of clears) next.delete(c);
    setParams(next, { replace: true });
    setCursors([""]);
  };
  const sessionOptions = (sessions.data?.sessions ?? [])
    .filter((x) => !x.session_id.includes("::"))
    .map((x) => {
      const who = x.user_id ? users.data?.get(x.user_id)?.email || x.user_id : "unknown user";
      const when = x.last_seen_at ? new Date(x.last_seen_at).toLocaleString() : "";
      return { value: x.session_id, label: `${who} · ${when} · ${usd(x.cost_usd)} · ${x.session_id.slice(0, 8)}` };
    });

  const peek = params.get("peek");
  const openPeek = useCallback(
    (id: string | null) =>
      setParams(
        (p) => {
          const n = new URLSearchParams(p);
          if (id) n.set("peek", id);
          else n.delete("peek");
          return n;
        },
        { replace: true },
      ),
    [setParams],
  );
  useEffect(() => {
    if (peek) document.querySelector(`[data-trace-row="${peek}"]`)?.scrollIntoView({ block: "nearest" });
  }, [peek]);
  const onRowClick = (e: MouseEvent<HTMLTableRowElement>, id: string) => {
    const t = e.target as HTMLElement;
    if (t.closest("a,button") && !t.closest("[data-trace-open]")) return;
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
    e.preventDefault();
    openPeek(peek === id ? null : id);
  };

  const set = (k: string, v: string) => {
    const next = new URLSearchParams(params);
    if (v) next.set(k, v);
    else next.delete(k);
    setParams(next, { replace: true });
    setCursors([""]);
  };

  return (
    <PageContainer>
      <SectionHeader title="Traces" description="Every turn, with the model and tool calls it caused." docs="monitor#traces" />
      <div className="mb-4 flex flex-wrap items-center gap-x-5 border-b border-border">
      <div role="tablist" aria-label="Traces views" className="flex gap-5">
        {VIEWS.map((v) => (
          <button
            key={v.value}
            type="button"
            role="tab"
            aria-selected={view === v.value}
            onClick={() => pick("view", v.value === "messages" ? "" : v.value)}
            className={cn("-mb-px inline-flex items-center gap-2 border-b-2 px-0 py-2.5 text-sm font-medium", view === v.value ? "border-primary text-foreground" : "border-transparent text-muted-foreground hover:text-foreground")}
          >
            {v.label}
            {v.value === "tools" && failingTools > 0 && <span className="rounded-full bg-warning/15 px-1.5 text-xs text-warning">{failingTools} failing</span>}
            {v.value === "feedback" && toReview > 0 && <span className="rounded-full bg-warning/15 px-1.5 text-xs text-warning">{toReview} to review</span>}
            {v.value === "failures" && failedSteps > 0 && <span className="rounded-full bg-destructive/15 px-1.5 font-mono text-xs text-destructive">{failedSteps.toLocaleString()}</span>}
            {v.value === "failures" && reportedProblems > 0 && <span title="Problems reported by agents" className="rounded-full bg-warning/15 px-1.5 font-mono text-xs text-warning">{reportedProblems.toLocaleString()}</span>}
          </button>
        ))}
      </div>
      <div className="ml-auto flex items-center gap-2 py-1.5">
        {(view === "tools" || view === "failures") && <SearchPicker compact width="w-40" label="app" placeholder="Any app" options={appOptions} value={appId} onSelect={(v) => pick("app_id", v, ["tool_name"])} />}
        <PeriodControl compact control={control} presets={presetsKept(q.data?.retention_days)} />
      </div>
      </div>
      {view !== "messages" ? (
        <>
          {view === "failures" ? <FailuresView period={period} appId={appId} /> : view === "feedback" ? <FeedbackView period={period} /> : <ToolsView kind={view === "tools" ? "tool" : "model"} period={period} appId={appId} />}
        </>
      ) : (
      <>
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <SearchPicker compact width="w-44" label="user" placeholder="Any user" options={userOptions} value={userId} onSelect={(v) => pick("user_id", v, ["session_id"])} />
        <SearchPicker compact width="w-44" label="app" placeholder="Any app" options={appOptions} value={appId} onSelect={(v) => pick("app_id", v, ["session_id"])} />
        <SearchPicker compact width="w-44" label="session" placeholder="Any session" options={sessionOptions} value={sessionId} onSelect={(v) => set("session_id", v)} />
        <Button type="button" variant={errorsOnly ? "default" : "outline"} aria-pressed={errorsOnly} onClick={() => set("errors", errorsOnly ? "" : "true")} className="h-7 px-3 text-xs font-normal">
          With errors
        </Button>
        <TraceSearchButton params={params} open={searchOpen} onToggle={() => setSearchOpen((o) => !o)} onClear={() => { const next = new URLSearchParams(params); for (const k of ["tool", "tool_failed", "model", "error", "min_cost", "min_duration_ms"]) next.delete(k); setParams(next, { replace: true }); setCursors([""]); }} />
      </div>

      <TraceSearch params={params} period={period} open={searchOpen} onChange={(k, v) => pick(k, v, k === "tool" && !v ? ["tool_failed"] : [])} />

      {q.isLoading ? (
        <TableLoading rows={8} />
      ) : tracesDisabled(q.error) ? (
        <GetStarted
          icon={Waypoints}
          title="Traces are off on this gateway"
          description="This gateway was started with TIDE_GATEWAY_TRACES=off. Restart it without this variable: every call is then recorded as a trace. TIDE_GATEWAY_TRACES_CONTENT=true also keeps the messages and the tool inputs and outputs. Up to v0.6.3, traces were on only with TIDE_GATEWAY_TRACES=true."
          docs="monitor#traces"
          features={[
            { icon: Waypoints, title: "Every step of a turn", text: "The model calls and tool calls one message caused, on a time axis." },
            { icon: Coins, title: "What it cost", text: "Split by agent, by model, and between fresh input, cache and output." },
            { icon: Layers, title: "The context, call by call", text: "Plotted against the model's window, with the share read from cache." },
            { icon: Wrench, title: "Tools, models, failures", text: "Which tools fail, which models are slow, every failed step." },
          ]}
        >
          <CopyBlock code={"TIDE_GATEWAY_TRACES_CONTENT=true"} />
        </GetStarted>
      ) : q.error ? (
        <TableError title="Could not load traces" onRetry={() => q.refetch()} />
      ) : !q.data?.items.length ? (
        <GetStarted
          icon={Waypoints}
          title="No trace in this window"
          description="A trace appears here a few seconds after a call is answered. Widen the period, or send a call through the gateway."
          docs="monitor#traces"
          features={[
            { icon: Waypoints, title: "Every step of a turn", text: "The model calls and tool calls one message caused, on a time axis." },
            { icon: Coins, title: "What it cost", text: "Split by agent, by model, and between fresh input, cache and output." },
            { icon: Layers, title: "The context, call by call", text: "Plotted against the model's window, with the share read from cache." },
            { icon: Wrench, title: "Tools, models, failures", text: "Which tools fail, which models are slow, every failed step." },
          ]}
        />
      ) : (
        <>
          <TableScroll maxHeight="640px">
            <table className="w-full text-sm">
              <thead className="sticky top-0 z-10 bg-card/95 text-left text-xs text-muted-foreground backdrop-blur">
                <tr>
                  <th className="px-3 py-2 font-normal">Started</th>
                  <th className="px-3 py-2 font-normal">Trace</th>
                  <th className="px-3 py-2 font-normal">User</th>
                  <th className="px-3 py-2 font-normal">App</th>
                  <th className="px-3 py-2 font-normal">Session</th>
                  <th className="px-3 py-2 text-right font-normal">Duration</th>
                  <th className="px-3 py-2 text-right font-normal">Steps</th>
                  <th className="px-3 py-2 text-right font-normal">Errors</th>
                  <th className="px-3 py-2 text-right font-normal">Cost</th>
                </tr>
              </thead>
              <tbody>
                {q.data.items.map((t) => (
                  <tr
                    key={t.trace_id}
                    data-peek-keep=""
                    data-trace-row={t.trace_id}
                    aria-selected={peek === t.trace_id}
                    onClick={(e) => onRowClick(e, t.trace_id)}
                    className={cn(
                      "cursor-pointer border-t border-border transition-colors hover:bg-muted/40",
                      peek === t.trace_id && "bg-primary/[0.06] shadow-[inset_2px_0_0_hsl(var(--primary))] hover:bg-primary/[0.08]",
                    )}
                  >
                    <td className="whitespace-nowrap px-3 py-2 tabular-nums text-muted-foreground">{new Date(t.start_ns / 1e6).toLocaleString()}</td>
                    <td className="px-3 py-2">
                      <Link to={`/traces/${t.trace_id}`} data-trace-open="" className="font-medium text-foreground hover:underline">{t.name}</Link>
                      <span className="ml-2 font-mono text-xs text-muted-foreground">{t.trace_id.slice(0, 8)}</span>
                    </td>
                    <td className="px-3 py-2">{t.user_id ? <button type="button" onClick={() => pick("user_id", t.user_id!, ["session_id"])} className="max-w-[220px] truncate text-left hover:underline" title="Show only this user's traces">{users.data?.get(t.user_id)?.email || users.data?.get(t.user_id)?.display_name || t.user_id}</button> : "—"}</td>
                    <td className="px-3 py-2">{t.app_id ? <Link to={`/apps/${encodeURIComponent(t.app_id)}`} className="hover:underline">{t.app_id}</Link> : "—"}</td>
                    <td className="px-3 py-2 font-mono text-xs">{t.session_id ? <Link to={`/sessions/${encodeURIComponent(t.session_id)}`} className="hover:underline">{t.session_id.slice(0, 12)}</Link> : "—"}</td>
                    <td className="px-3 py-2 text-right tabular-nums">{dur((t.end_ns - t.start_ns) / 1e6)}</td>
                    <td className="px-3 py-2 text-right tabular-nums">{t.spans}</td>
                    <td className={`px-3 py-2 text-right tabular-nums ${t.errors ? "text-destructive" : ""}`}>{t.errors}</td>
                    <td className="px-3 py-2 text-right tabular-nums">{usd(t.cost_usd)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableScroll>
          <TracePeek traceId={peek} items={q.data.items} onOpen={openPeek} onClose={() => openPeek(null)} />
          <Pager
            page={cursors.length}
            label={`${q.data.items.length} traces`}
            hasPrevious={cursors.length > 1}
            hasNext={q.data.has_more}
            loading={q.isFetching}
            onPrevious={() => setCursors((c) => c.slice(0, -1))}
            onNext={() => q.data?.next_cursor && setCursors((c) => [...c, q.data!.next_cursor!])}
          />
        </>
      )}
      </>
      )}
    </PageContainer>
  );
}
