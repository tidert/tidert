import { useCallback, useMemo, useState } from "react";
import { TableEmpty, TableError, TableLoading } from "@/components/admin/TableStates";
import { TraceWaterfall } from "@/components/traces/TraceWaterfall";
import { InsightStrip, TraceTabs } from "@/components/traces/TraceAnalysis";
import { tracesDisabled, useTrace } from "@/lib/api/traces";
import { useUserDirectory } from "@/lib/api/auth";
import { useModels } from "@/lib/api/config";
import { buildTrace } from "@/lib/traces/tree";
import { insights, type PriceBook, type Windows } from "@/lib/traces/insights";

export function useCatalog(): { prices: PriceBook; windows: Windows } {
  const models = useModels();
  return useMemo(() => {
    const rows = models.data?.rows ?? [];
    const find = (m: string) => rows.find((r) => r.alias === m) ?? rows.find((r) => m.endsWith(`/${r.alias}`) || r.alias.endsWith(`/${m}`));
    return {
      prices: (m: string) => {
        const r = find(m);
        return r ? { input: r.cost_per_1k_input_tokens, output: r.cost_per_1k_output_tokens, cacheRead: r.cost_per_1k_cache_read_tokens, cacheWrite: r.cost_per_1k_cache_write_tokens } : undefined;
      },
      windows: (m: string) => find(m)?.max_context_tokens ?? undefined,
    };
  }, [models.data]);
}

export function useTraceView(rawId: string) {
  const id = rawId.toLowerCase();
  const q = useTrace(id);
  const trace = useMemo(() => (q.data ? buildTrace(q.data.spans) : null), [q.data]);
  const first = q.data?.spans.find((s) => s.session_id || s.app_id || s.user_id);
  const users = useUserDirectory();
  const catalog = useCatalog();
  const said = useMemo(() => (trace ? insights(trace, catalog.prices, catalog.windows) : []), [trace, catalog]);
  const root = trace?.roots[0];
  const userId = first?.user_id;
  const who = userId ? users.data?.get(userId)?.email || users.data?.get(userId)?.display_name || userId : "";
  const spans = q.data?.spans ?? [];
  const startNs = spans.length ? Math.min(...spans.map((s) => s.start_ns)) : 0;
  const endNs = spans.length ? Math.max(...spans.map((s) => s.end_ns)) : 0;
  return { id, valid: /^[0-9a-f]{32}$/i.test(rawId), q, trace, first, who, root, said, ...catalog, started: startNs ? new Date(startNs / 1e6) : null, durationMs: endNs > startNs ? (endNs - startNs) / 1e6 : 0 };
}

export type TraceViewData = ReturnType<typeof useTraceView>;

export function TraceBody({ view, initialStep, onSelect }: { view: TraceViewData; initialStep?: string | null; onSelect?: (stepId: string | null) => void }) {
  const { q, trace, said, prices, windows, valid } = view;
  const [focus, setFocus] = useState<{ id: string; n: number } | undefined>(() => (initialStep ? { id: initialStep, n: 0 } : undefined));
  const [tab, setTab] = useState("steps");
  const [lastStep, setLastStep] = useState<string | null>(initialStep ?? null);
  const focusOn = useCallback((stepId: string) => {
    setTab("steps");
    setFocus((f) => ({ id: stepId, n: (f?.n ?? 0) + 1 }));
  }, []);
  const select = useCallback(
    (stepId: string | null) => {
      if (stepId) setLastStep(stepId);
      onSelect?.(stepId);
    },
    [onSelect],
  );

  if (!valid) return <TableEmpty title="Not a trace id" description="A trace id is 32 hexadecimal characters." />;
  if (q.isLoading) return <TableLoading rows={10} />;
  if (tracesDisabled(q.error)) return <TableEmpty title="No trace with this id" description="It may be past the retention, or traces are not stored on this gateway (TIDE_GATEWAY_TRACES)." />;
  if (q.error) return <TableError title="Could not load the trace" onRetry={() => q.refetch()} />;
  if (!trace) return null;
  return (
    <>
      {q.data?.truncated && <p className="mb-3 text-sm text-warning">This trace has more steps than the gateway returns at once; the latest ones are not shown.</p>}
      <InsightStrip items={said} onFocus={focusOn} onErrors={() => setTab("errors")} />
      <TraceTabs
        trace={trace}
        prices={prices}
        windows={windows}
        onFocus={focusOn}
        tab={tab}
        onTab={setTab}
        selected={lastStep}
        steps={<TraceWaterfall trace={trace} focus={focus} onSelect={select} bare windowOf={windows} />}
      />
    </>
  );
}
