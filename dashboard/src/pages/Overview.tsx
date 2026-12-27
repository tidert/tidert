import { Activity, AlertTriangle, CheckCircle2, Heart } from 'lucide-react';
import { Link } from 'react-router-dom';
import { PageContainer, SectionHeader } from '@/components/admin/Primitives';
import { UserCell } from '@/components/admin/UserCell';
import { Panel, SpendOverview } from '@/components/admin/SpendOverview';
import { PeriodControl } from '@/components/admin/PeriodControl';
import { usePeriod, type Period } from '@/lib/period';
import { useUsageAnomalies, useUsageRequestsAdmin } from '@/lib/api/usage';
import { useTraceFailures } from '@/lib/api/traces';
import { FirstCall } from '@/components/admin/FirstCall';
import { useHealthz, useReadyz } from '@/lib/api/health';
import { useCostCap, useUpdateCostCap, useDisableCostCap } from '@/lib/api/costcap';
import { useEffect, useState, type ReactNode } from 'react';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { TableScroll } from '@/components/ui/table-scroll';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import {
  Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from '@/components/ui/select';
import { toast } from 'sonner';
import { Paged } from "@/components/admin/Paged";
import { TabLink } from "@/components/admin/TabbedCard";
import { LiveCompact, LiveStatus, ProviderKeys } from "@/components/admin/LiveNow";
import { useLiveDispatch } from "@/lib/api/live";
import { cn } from "@/lib/utils";

export default function Overview() {
  const control = usePeriod("30d");
  const firstCall = useUsageRequestsAdmin({ limit: 1, days: 3650 });
  const empty = firstCall.isSuccess && firstCall.data.items.length === 0;
  const { refetch } = firstCall;
  useEffect(() => {
    if (!empty) return;
    const t = setInterval(() => void refetch(), 5_000);
    return () => clearInterval(t);
  }, [empty, refetch]);
  return (
    <PageContainer className={empty ? undefined : "pb-6 lg:flex lg:h-[calc(100svh-3rem)] lg:min-h-[640px] lg:flex-col"}>
      <SectionHeader docs="monitor#overview"
        title="Overview" description="Spend, users and trend." action={empty ? undefined : <PeriodControl control={control} presets={["7d", "30d", "90d", "1y", "all"]} />} />
      {empty ? (
        <FirstCall />
      ) : (
        <SpendOverview
          period={control.period}
          attention={<AttentionCard period={control.period} />}
          live={
            <Panel title="Live" label="Live" action={<LiveStatus />} className="lg:h-auto">
              <LiveCompact />
            </Panel>
          }
        />
      )}
    </PageContainer>
  );
}

type Sheet = "health" | "cap" | "anomalies";

const SHEETS: Record<Sheet, { title: string; description: string }> = {
  health: { title: "Health", description: "The gateway's probes, and each provider key as the gateway sees it right now." },
  cap: { title: "Spend cap", description: "A ceiling on what the whole gateway spends per day or per month. Past it, calls are refused with 402." },
  anomalies: { title: "Anomalies", description: "Users whose spend yesterday was far from their usual, measured against the 14 days before." },
};

function AttentionRow({ tone, title, detail, to, onClick }: { tone: "bad" | "warn"; title: ReactNode; detail?: ReactNode; to?: string; onClick?: () => void }) {
  const inner = (
    <>
      <AlertTriangle className={cn("mt-0.5 h-4 w-4 shrink-0", tone === "bad" ? "text-destructive" : "text-warning")} />
      <span className="min-w-0 flex-1">
        <span className="block truncate text-sm">{title}</span>
        {detail && <span className="block truncate text-xs text-muted-foreground">{detail}</span>}
      </span>
    </>
  );
  const cls = "flex w-full items-start gap-3 px-3 py-2 text-left hover:bg-muted/40";
  return (
    <li>
      {to ? <Link to={to} className={cls}>{inner}</Link> : <button type="button" onClick={onClick} className={cls}>{inner}</button>}
    </li>
  );
}

function AttentionCard({ period }: { period: Period }) {
  const [sheet, setSheet] = useState<Sheet | null>(null);
  const anomalies = useUsageAnomalies(14, 2.0, 20);
  const cap = useCostCap();
  const healthz = useHealthz();
  const readyz = useReadyz();
  const dispatch = useLiveDispatch();
  const failures = useTraceFailures(period.span);

  const probesKnown = !!healthz.data && !!readyz.data;
  const probesOk = !!healthz.data?.ok && !!readyz.data?.ok;
  const blocked = dispatch.data?.blocked_count ?? 0;
  const healthy = probesOk && blocked === 0;
  const anomalyCount = anomalies.data?.anomalies.length ?? 0;
  const c = cap.data;
  const capHot = !!c?.enforcement_on && (c.would_block_next || c.used_percent >= 80);
  const open = (failures.data?.causes ?? [])
    .filter((f) => f.status === "open" || f.status === "regressed")
    .sort((a, b) => b.count - a.count);

  const rows: ReactNode[] = [];
  if (probesKnown && !probesOk) rows.push(<AttentionRow key="probes" tone="bad" title="The gateway reports it is not ready" detail="/healthz or /readyz is failing" onClick={() => setSheet("health")} />);
  if (blocked > 0) rows.push(<AttentionRow key="keys" tone="bad" title={`${blocked} provider key${blocked === 1 ? " is" : "s are"} blocked`} detail="calls go to the other keys, or fail without one" onClick={() => setSheet("health")} />);
  if (capHot && c) rows.push(<AttentionRow key="cap" tone={c.would_block_next ? "bad" : "warn"} title={c.would_block_next ? "The spend cap is reached: calls are refused" : `The spend cap is ${c.used_percent.toFixed(0)}% used`} detail={`${usd4(c.spent_usd)} of $${c.cap_usd.toFixed(2)} this ${c.period === "daily" ? "day" : "month"}`} onClick={() => setSheet("cap")} />);
  if (anomalyCount > 0) rows.push(<AttentionRow key="anomalies" tone="warn" title={`${anomalyCount} user${anomalyCount === 1 ? "" : "s"} spent unusually yesterday`} detail="compared with their 14 days before" onClick={() => setSheet("anomalies")} />);
  let shownFailures = 0;
  for (const f of open) {
    if (rows.length >= 5) break;
    shownFailures++;
    rows.push(
      <AttentionRow
        key={`${f.kind}|${f.step}|${f.code}|${f.message}`}
        tone={f.status === "regressed" ? "bad" : "warn"}
        title={<><span className="font-mono text-xs">{f.step || f.kind}</span> failed {f.count.toLocaleString()} time{f.count === 1 ? "" : "s"}{f.status === "regressed" ? ", again after a fix" : ""}</>}
        detail={f.code || f.message}
        to="/traces?view=failures"
      />,
    );
  }
  const more = open.length - shownFailures;

  return (
    <>
      <Panel title="Needs attention" label="Needs attention" action={open.length > 0 ? <TabLink to="/traces?view=failures">All failures →</TabLink> : undefined} className="h-72 lg:h-auto">
        {rows.length === 0 ? (
          <div className="m-auto flex flex-col items-center gap-2 text-center">
            <CheckCircle2 className="h-6 w-6 text-success" />
            <p className="text-sm">Nothing needs attention</p>
            <p className="text-xs text-muted-foreground">No open failure, no anomaly, the gateway and its keys are healthy.</p>
          </div>
        ) : (
          <ul className="-mx-3 min-h-0 flex-1 divide-y divide-border overflow-hidden">{rows}</ul>
        )}
        <div className="mt-3 flex shrink-0 flex-wrap gap-x-4 gap-y-1 border-t border-border pt-3 text-xs text-muted-foreground">
          <button type="button" onClick={() => setSheet("health")} className="inline-flex items-center gap-1.5 hover:text-foreground">
            <span className={cn("inline-flex h-2 w-2 rounded-full", !probesKnown ? "bg-muted-foreground" : healthy ? "bg-success" : "bg-destructive")} />
            Health
          </button>
          <button type="button" onClick={() => setSheet("cap")} className="hover:text-foreground">
            Spend cap: {!c ? "—" : !c.enforcement_on ? "off" : c.would_block_next ? "reached" : `${c.used_percent.toFixed(0)}%`}
          </button>
          <button type="button" onClick={() => setSheet("anomalies")} className="hover:text-foreground">
            Anomalies: {anomalies.data ? anomalyCount : "—"}
          </button>
          {more > 0 && <Link to="/traces?view=failures" className="ml-auto hover:text-foreground">{more} more failure{more === 1 ? "" : "s"}</Link>}
        </div>
      </Panel>
      <Dialog open={sheet !== null} onOpenChange={(o) => !o && setSheet(null)}>
        <DialogContent className="max-w-3xl">
          {sheet && (
            <>
              <DialogHeader>
                <DialogTitle>{SHEETS[sheet].title}</DialogTitle>
                <DialogDescription>{SHEETS[sheet].description}</DialogDescription>
              </DialogHeader>
              <div className="max-h-[70vh] overflow-auto">
                {sheet === "health" ? (
                  <div className="space-y-4">
                    <InfraHealthPanel />
                    <ProviderKeys />
                  </div>
                ) : sheet === "cap" ? (
                  <CostCapPanel />
                ) : (
                  <AnomaliesPanel />
                )}
              </div>
            </>
          )}
        </DialogContent>
      </Dialog>
    </>
  );
}

const usd4 = (n: number) => `$${n.toFixed(n < 1 ? 4 : 2)}`;


// ── Infra health panel (polls /healthz + /readyz every 5s) ─────────


function InfraHealthPanel() {
  const live = useHealthz();
  const ready = useReadyz();

  return (
    <div>

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <HealthCell label="/healthz" probe={live.data} icon={Heart} />
        <HealthCell label="/readyz" probe={ready.data} icon={Activity} />
      </div>
    </div>
  );
}


function HealthCell({
  label,
  probe,
  icon: Icon,
}: {
  label: string;
  probe: { ok: boolean; status: number; latency_ms: number; detail?: unknown } | undefined;
  icon: React.ComponentType<{ className?: string }>;
}) {
  if (!probe) {
    return (
      <div className="rounded-md border border-border/30 bg-background/40 p-3">
        <div className="flex items-center gap-2">
          <Icon className="h-3 w-3 text-muted-foreground" />
          <span className="text-xs font-medium text-muted-foreground">
            {label}
          </span>
        </div>
        <div className="mt-1 font-mono text-base font-semibold text-muted-foreground">
          probing…
        </div>
      </div>
    );
  }
  const tone = probe.ok ? 'text-success' : 'text-destructive';
  return (
    <div className="rounded-md border border-border/30 bg-background/40 p-3">
      <div className="flex items-center gap-2">
        <Icon className={`h-3 w-3 ${tone}`} />
        <span className="text-xs font-medium text-muted-foreground">
          {label}
        </span>
      </div>
      <div className={`mt-1 font-mono text-base font-semibold ${tone}`}>
        {probe.ok ? `OK · ${probe.latency_ms}ms` : `${probe.status || 'ERR'} · ${probe.latency_ms}ms`}
      </div>
      {!probe.ok && typeof probe.detail === 'string' && (
        <div className="mt-1 truncate font-mono text-xs text-muted-foreground">
          {probe.detail}
        </div>
      )}
    </div>
  );
}


// ── Org-wide cost cap (global kill-switch on chat $) ─────────────────


function CostCapPanel() {
  const q = useCostCap();
  const update = useUpdateCostCap();
  const disable = useDisableCostCap();

  const [draftCap, setDraftCap] = useState<string>("");
  const [draftPeriod, setDraftPeriod] = useState<"daily" | "monthly">("monthly");

  if (q.isLoading) {
    return (
      <div>
        <div className="text-xs text-muted-foreground">Loading cost cap…</div>
      </div>
    );
  }
  if (q.error || !q.data) {
    return (
      <div>
        <div className="text-xs text-destructive">
          Failed to load cost cap: {String((q.error as Error)?.message ?? "unknown")}
        </div>
      </div>
    );
  }
  const s = q.data;

  const onSave = async () => {
    const n = parseFloat(draftCap);
    if (isNaN(n) || n < 0) {
      toast.error("cap_usd must be a non-negative number");
      return;
    }
    try {
      await update.mutateAsync({ cap_usd: n, period: draftPeriod });
      toast.success(`Cost cap set: $${n} / ${draftPeriod}`);
      setDraftCap("");
    } catch (exc) {
      toast.error(`Save failed: ${(exc as Error).message}`);
    }
  };

  const onDisable = async () => {
    if (!confirm("Disable the global cost cap? Chat traffic will run with no $ ceiling until you re-enable.")) return;
    try {
      await disable.mutateAsync();
      toast.success("Cost cap disabled");
    } catch (exc) {
      toast.error(`Disable failed: ${(exc as Error).message}`);
    }
  };



  return (
    <div>

      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <div className="rounded-md border border-border/30 bg-background/40 p-3">
          <div className="text-xs font-medium text-muted-foreground">
            cap
          </div>
          <div className="mt-1 text-lg font-semibold tabular-nums">
            {s.enforcement_on ? `$${s.cap_usd.toFixed(2)}` : "—"}
          </div>
          <div className="mt-0.5 text-xs text-muted-foreground">
            per {s.period}
          </div>
        </div>
        <div className="rounded-md border border-border/30 bg-background/40 p-3">
          <div className="text-xs font-medium text-muted-foreground">
            spent
          </div>
          <div className="mt-1 text-lg font-semibold tabular-nums">
            ${s.spent_usd.toFixed(4)}
          </div>
          {s.enforcement_on && (
            <div className="mt-0.5 text-xs text-muted-foreground">
              {s.used_percent.toFixed(1)}% used
            </div>
          )}
        </div>
        <div className="rounded-md border border-border/30 bg-background/40 p-3">
          <div className="text-xs font-medium text-muted-foreground">
            period start
          </div>
          <div className="mt-1 text-sm font-semibold tabular-nums">
            {new Date(s.period_start).toLocaleString()}
          </div>
        </div>
        <div className="rounded-md border border-border/30 bg-background/40 p-3">
          <div className="text-xs font-medium text-muted-foreground">
            next request
          </div>
          <div className={`mt-1 font-mono text-sm font-semibold ${s.would_block_next ? "text-destructive" : "text-success"}`}>
            {s.would_block_next ? "WILL BE 402'd" : "WILL PASS"}
          </div>
        </div>
      </div>

      {s.enforcement_on && (
        <div className="mt-4 h-2 w-full overflow-hidden rounded-full bg-secondary">
          <div
            className={`h-full rounded-full transition-all ${
              s.would_block_next
                ? "bg-destructive"
                : s.used_percent >= 80
                  ? "bg-warning"
                  : "bg-success"
            }`}
            style={{ width: `${Math.min(100, s.used_percent)}%` }}
          />
        </div>
      )}

      <div className="mt-4 grid gap-3 sm:grid-cols-[1fr_140px_auto_auto]">
        <Input
          type="number"
          step="0.01"
          min={0}
          value={draftCap}
          onChange={(e) => setDraftCap(e.target.value)}
          placeholder={s.enforcement_on ? `$${s.cap_usd}` : "new cap (USD)"}
          className="font-mono text-sm"
        />
        <Select value={draftPeriod} onValueChange={(v) => setDraftPeriod(v as "daily" | "monthly")}>
          <SelectTrigger className="font-mono text-xs">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="daily" className="text-xs">daily</SelectItem>
            <SelectItem value="monthly" className="text-xs">monthly</SelectItem>
          </SelectContent>
        </Select>
        <Button onClick={onSave} disabled={update.isPending || !draftCap} size="sm">
          {update.isPending ? "saving…" : "save"}
        </Button>
        <Button
          onClick={onDisable}
          disabled={disable.isPending || !s.enforcement_on}
          variant="outline"
          size="sm"
        >
          {disable.isPending ? "disabling…" : "disable"}
        </Button>
      </div>
    </div>
  );
}


// ── Anomalies panel ─────────────────────────────────────────────────


function AnomaliesPanel() {
  const a = useUsageAnomalies(14, 2.0, 20);

  return (
    <div>

      {a.isLoading ? (
        <div className="text-xs text-muted-foreground">Loading...</div>
      ) : !a.data || a.data.anomalies.length === 0 ? (
        <div className="text-xs text-muted-foreground">
          No anomalies detected for {a.data?.yesterday_date ?? "yesterday"}.
        </div>
      ) : (
        <Paged rows={a.data.anomalies}>{(pageRows) => (
        <TableScroll surface={false}>
          <table className="w-full text-sm">
            <thead>
              <tr className="border-b border-border/30 text-left text-xs font-medium text-foreground">
                <th className="pb-2 font-normal">user</th>
                <th className="pb-2 font-normal">kind</th>
                <th className="pb-2 text-right font-normal">z-score</th>
                <th className="pb-2 text-right font-normal">yesterday cost</th>
                <th className="pb-2 text-right font-normal">baseline mean</th>
                <th className="pb-2 text-right font-normal">yesterday reqs</th>
              </tr>
            </thead>
            <tbody className="font-mono text-xs">
              {pageRows.map((row) => (
                <tr key={row.user_id} className="border-b border-border/10 hover:bg-muted/20">
                  <td className="py-2">
                    <UserCell user_id={row.user_id} />
                  </td>
                  <td className="py-2">
                    <span
                      className={`inline-flex rounded px-1.5 py-0.5 text-xs font-medium ${
                        row.kind === "spike"
                          ? "bg-warning/20 text-warning"
                          : row.kind === "idle"
                            ? "bg-muted text-muted-foreground"
                            : "bg-info/20 text-info"
                      }`}
                    >
                      {row.kind}
                    </span>
                  </td>
                  <td className="py-2 text-right">{row.z_score?.toFixed(2) ?? "-"}</td>
                  <td className="py-2 text-right">${row.yesterday_cost_usd.toFixed(6)}</td>
                  <td className="py-2 text-right text-muted-foreground">
                    ${row.baseline_mean_cost_usd.toFixed(6)}
                  </td>
                  <td className="py-2 text-right">{row.yesterday_requests}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableScroll>
        )}</Paged>
      )}
    </div>
  );
}


// ── Live activity panel (last 60s, refreshes every 5s) ──────────────


