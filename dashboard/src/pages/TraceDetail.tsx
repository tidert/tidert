import { AddToDataset } from "@/components/admin/AddToDataset";
import { useCallback, useMemo, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { ArrowLeft, Check, ChevronLeft, ChevronRight, Copy, Download } from "lucide-react";
import { PageContainer } from "@/components/admin/Primitives";
import { Button } from "@/components/ui/button";
import { useTraces } from "@/lib/api/traces";
import { TraceBody, useTraceView } from "@/components/traces/TraceView";

/** One trace: what happened in a sentence each, the waterfall of every agent, tool and model call, and where the time and money went. */
export default function TraceDetail() {
  const { traceId = "" } = useParams<{ traceId: string }>();
  const [params, setParams] = useSearchParams();
  const nav = useNavigate();
  const view = useTraceView(traceId);
  const { id, q, trace, first, who, root, started } = view;
  const [copied, setCopied] = useState(false);
  const onSelect = useCallback(
    (stepId: string | null) => {
      setParams(
        (p) => {
          const n = new URLSearchParams(p);
          if (stepId) n.set("step", stepId);
          else n.delete("step");
          return n;
        },
        { replace: true },
      );
    },
    [setParams],
  );

  const sessionTraces = useTraces({ sessionId: first?.session_id, hours: 24 * 30, limit: 200, enabled: !!first?.session_id });
  const ordered = useMemo(() => [...(sessionTraces.data?.items ?? [])].sort((a, b) => a.start_ns - b.start_ns), [sessionTraces.data]);
  const at = ordered.findIndex((t) => t.trace_id === id);
  const prev = first?.session_id && at > 0 ? ordered[at - 1] : undefined;
  const next = first?.session_id && at >= 0 && at < ordered.length - 1 ? ordered[at + 1] : undefined;

  const exportJson = () => {
    const blob = new Blob([JSON.stringify(q.data, null, 2)], { type: "application/json" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = `trace-${id}.json`;
    a.click();
    URL.revokeObjectURL(a.href);
  };

  return (
    <PageContainer>
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <Button variant="ghost" size="sm" onClick={() => nav(-1)}>
          <ArrowLeft className="mr-1 h-4 w-4" /> Back
        </Button>
        <div className="ml-auto flex flex-wrap items-center gap-1.5">
          {first?.session_id && (
            <>
              {prev ? (
                <Button variant="outline" size="sm" asChild>
                  <Link to={`/traces/${prev.trace_id}`}><ChevronLeft className="mr-1 h-4 w-4" />Previous message</Link>
                </Button>
              ) : (
                <Button variant="outline" size="sm" disabled><ChevronLeft className="mr-1 h-4 w-4" />Previous message</Button>
              )}
              {next ? (
                <Button variant="outline" size="sm" asChild>
                  <Link to={`/traces/${next.trace_id}`}>Next message<ChevronRight className="ml-1 h-4 w-4" /></Link>
                </Button>
              ) : (
                <Button variant="outline" size="sm" disabled>Next message<ChevronRight className="ml-1 h-4 w-4" /></Button>
              )}
              <Button variant="outline" size="sm" asChild>
                <Link to={`/sessions/${encodeURIComponent(first.session_id)}`}>Open the session</Link>
              </Button>
            </>
          )}
          {q.data && (
            <Button variant="outline" size="sm" onClick={exportJson}>
              <Download className="mr-1 h-4 w-4" /> Export JSON
            </Button>
          )}
        </div>
      </div>

      <header className="mb-4">
        <h2 className="text-2xl font-semibold tracking-tight">
          {root ? <>{root.label}{root.detail && <span className="font-normal text-muted-foreground"> · {root.detail}</span>}</> : "Trace"}
        </h2>
        <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-muted-foreground">
          {who && <Link to={`/users/${encodeURIComponent(first!.user_id!)}`} className="hover:text-foreground">{who}</Link>}
          {first?.app_id && <Link to={`/apps/${encodeURIComponent(first.app_id)}`} className="hover:text-foreground">{first.app_id}</Link>}
          {started && <span>{started.toLocaleString()}</span>}
          <button
            type="button"
            onClick={() => void navigator.clipboard?.writeText(id).then(() => { setCopied(true); setTimeout(() => setCopied(false), 1400); })}
            className="inline-flex items-center gap-1 font-mono text-xs hover:text-foreground"
            title="Copy the trace id"
          >
            {id.slice(0, 16)}… {copied ? <Check className="h-3 w-3" /> : <Copy className="h-3 w-3" />}
          </button>
          {trace && <AddToDataset traceId={id} sessionId={first?.session_id} label={first?.session_id ? "Add this turn to a dataset" : "Add to a dataset"} />}
        </div>
      </header>

      <TraceBody view={view} initialStep={params.get("step")} onSelect={onSelect} />
    </PageContainer>
  );
}
