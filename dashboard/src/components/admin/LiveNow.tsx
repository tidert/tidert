import { Link } from "react-router-dom";
import { useUserDirectory } from "@/lib/api/auth";
import { useCredentials } from "@/lib/api/config";
import { useLiveDispatch, type LiveViewSession } from "@/lib/api/live";
import { useLiveSessions, useUsageLive } from "@/lib/api/usage";
import { cn } from "@/lib/utils";
import { ago, useNow } from "@/lib/now";
import { usd } from "@/lib/spend";

function Tile({ label, value, hint, tone }: { label: string; value: string; hint?: string; tone?: "live" | "bad" }) {
  return (
    <div className="rounded-md border border-border/40 bg-background/40 px-3 py-2.5">
      <div className="text-xs font-medium text-muted-foreground">{label}</div>
      <div className={cn("mt-1 text-lg font-semibold tabular-nums", tone === "live" && "text-primary", tone === "bad" && "text-destructive")}>{value}</div>
      {hint && <div className="text-xs text-muted-foreground">{hint}</div>}
    </div>
  );
}

const SHOWN = 5;

function dur(s: number): string {
  if (s < 60) return `${s} s`;
  if (s < 3600) return `${Math.floor(s / 60)} min ${String(s % 60).padStart(2, "0")} s`;
  return `${Math.floor(s / 3600)} h ${String(Math.floor((s % 3600) / 60)).padStart(2, "0")} min`;
}

const secs = (now: number, iso?: string | null) => (iso ? Math.max(0, Math.floor((now - new Date(iso).getTime()) / 1000)) : 0);

type Stats = {
  requests: number;
  cost_usd: number;
  errors: number;
  p50_latency_ms: number | null;
  p95_latency_ms: number | null;
  last_event_at: string | null;
};

function useLive() {
  const dispatch = useLiveDispatch();
  const view = dispatch.data?.view;
  const streamed = !!view;
  const waiting = !dispatch.data && !dispatch.error;
  const usage = useUsageLive(60, !streamed && !waiting);
  const sessions = useLiveSessions(300, 20, !streamed && !waiting);
  const stats: Stats | undefined = view?.stats ?? usage.data;
  const rows: LiveViewSession[] = view
    ? view.working.sessions
    : (sessions.data?.sessions ?? []).map((s) => ({ ...s, running: 0 }));
  const total = view ? view.working.total : sessions.data?.total;
  return {
    dispatch,
    streamed,
    stats,
    rows,
    total,
    exact: view ? view.working.exact : true,
    running: view ? view.stats.running_calls : dispatch.data?.inflight,
    instances: view?.instances ?? 1,
    loading: !view && sessions.isLoading,
    updatedAt: streamed ? dispatch.receivedAt : usage.dataUpdatedAt || null,
  };
}

export function LiveStatus() {
  const { dispatch, streamed, updatedAt, instances } = useLive();
  const now = useNow();
  const fresh = updatedAt ? Math.max(0, Math.round((now - updatedAt) / 1000)) : null;
  const on = dispatch.connected && streamed && fresh !== null && fresh <= 3;
  return (
    <span className="flex items-center gap-2 text-xs text-muted-foreground" title={streamed ? "Pushed by the gateway every second" : "This gateway does not push the whole view: it is read every few seconds"}>
      <span className="relative flex h-2 w-2">
        <span className={cn("absolute inset-0 rounded-full opacity-60", on && "animate-ping", on ? "bg-success" : "bg-muted-foreground")} />
        <span className={cn("relative inline-flex h-2 w-2 rounded-full", on ? "bg-success" : "bg-muted-foreground")} />
      </span>
      {on ? "Live" : dispatch.connected && !streamed ? "Every 5 s" : "Reconnecting"}
      {instances > 1 && <span>· {instances} instances</span>}
      {!on && fresh !== null && <span>· updated {fresh} s ago</span>}
    </span>
  );
}

export function LiveNow() {
  const { stats: d, rows, total, exact, running, loading } = useLive();
  const dir = useUserDirectory();
  const now = useNow();
  const who = (id: string) => {
    const u = dir.data?.get(id);
    return u?.email || u?.display_name || (id ? (id.length > 14 ? `${id.slice(0, 12)}…` : id) : "unknown user");
  };

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
        <Tile label="Running now" value={running !== undefined ? String(running) : "—"} hint="calls in progress" tone={running ? "live" : undefined} />
        <Tile label="Calls / min" value={d ? String(d.requests) : "—"} hint="answered, last 60 s" />
        <Tile label="Conversations" value={total !== undefined ? `${exact ? "" : "about "}${total}` : "—"} hint="active, last 5 min" />
        <Tile label="Spend" value={d ? usd(d.cost_usd) : "—"} hint="last 60 s" />
        <Tile label="Latency p50" value={d?.p50_latency_ms != null ? `${(d.p50_latency_ms / 1000).toFixed(1)} s` : "—"} hint={d?.p95_latency_ms != null ? `p95 ${(d.p95_latency_ms / 1000).toFixed(1)} s` : "last 60 s"} />
        <Tile label="Errors" value={d ? String(d.errors) : "—"} hint="last 60 s" tone={d && d.errors > 0 ? "bad" : undefined} />
      </div>

      {loading ? null : rows.length === 0 ? (
        <p className="text-xs text-muted-foreground">
          Nobody is working right now.{d?.last_event_at ? ` Last call ${ago(now, d.last_event_at)}.` : ""}
        </p>
      ) : (
        <div>
          <div className="mb-2 flex items-baseline justify-between">
            <div className="text-sm font-medium">Working now</div>
            {(total ?? rows.length) > SHOWN && (
              <Link to="/sessions" className="text-xs text-muted-foreground hover:text-foreground hover:underline">
                See all {exact ? "" : "about "}{total}
              </Link>
            )}
          </div>
          <ul aria-label="Working now" className="divide-y divide-border rounded-md border border-border">
            {rows.slice(0, SHOWN).map((s) => {
              const busy = s.running > 0;
              const quiet = !busy && now - new Date(s.last_call_at).getTime() > 30_000;
              const when = busy ? `running ${dur(secs(now, s.running_since))}` : ago(now, s.last_call_at);
              const calls = [s.calls > 0 ? `${s.calls} call${s.calls === 1 ? "" : "s"}` : "", busy ? `${s.running} running` : ""].filter(Boolean).join(" · ");
              return (
                <li key={s.session_id} data-running={busy || undefined}>
                  <Link to={`/sessions/${encodeURIComponent(s.session_id)}`} className="grid grid-cols-[auto_1fr_auto] items-center gap-3 px-3 py-2.5 hover:bg-muted/40 md:grid-cols-[auto_minmax(0,2fr)_minmax(0,1.5fr)_repeat(4,auto)]">
                    <span className="relative flex h-2 w-2">
                      {!quiet && <span className={cn("absolute inset-0 animate-ping rounded-full opacity-60", busy ? "bg-success" : "bg-primary")} />}
                      <span className={cn("relative inline-flex h-2 w-2 rounded-full", busy ? "bg-success" : quiet ? "bg-muted-foreground/50" : "bg-primary")} />
                    </span>
                    <span className="min-w-0">
                      <span className="block truncate text-sm">{who(s.user_id)}</span>
                      <span className="block truncate font-mono text-xs text-muted-foreground md:hidden">{s.app_id || "—"} · {when}</span>
                    </span>
                    <span className="hidden min-w-0 truncate font-mono text-xs text-muted-foreground md:block">{s.app_id || "—"} · {s.model || "—"}</span>
                    <span className="hidden text-xs tabular-nums text-muted-foreground md:block">{s.agents > 1 ? `${s.agents} agents` : "1 agent"}</span>
                    <span className="hidden text-xs tabular-nums text-muted-foreground md:block">{calls}{s.errors > 0 && <span className="text-destructive"> · {s.errors} errors</span>}</span>
                    <span className="text-sm tabular-nums">{usd(s.cost_usd)}</span>
                    <span className={cn("hidden w-28 text-right text-xs tabular-nums md:block", busy ? "font-medium text-success" : "text-muted-foreground")}>{when}</span>
                  </Link>
                </li>
              );
            })}
          </ul>
        </div>
      )}
    </div>
  );
}

export function ProviderKeys() {
  const dispatch = useLiveDispatch();
  const creds = useCredentials();
  const names = new Map((creds.data?.rows ?? []).map((c) => [c.id, `${c.provider_slug} · ${c.label}`]));
  const rows = dispatch.data?.rows ?? [];
  return (
    <div>
      <div className="mb-2 flex items-baseline justify-between">
        <div className="text-sm font-medium">Provider keys</div>
        <div className="text-xs text-muted-foreground">pushed live by the gateway</div>
      </div>
      {!dispatch.data ? (
        <p className="py-4 text-center text-xs text-muted-foreground">{dispatch.error ?? "Connecting…"}</p>
      ) : rows.length === 0 ? (
        <p className="py-4 text-center text-sm text-muted-foreground">No provider key has been used since the gateway started.</p>
      ) : (
        <ul className="divide-y divide-border rounded-md border border-border">
          {rows.map((r) => (
            <li key={r.cred_id} className="grid grid-cols-[1fr_auto] items-center gap-3 px-3 py-2.5 md:grid-cols-[minmax(0,1fr)_repeat(4,auto)]">
              <span className="truncate text-sm">{names.get(r.cred_id) ?? `${r.cred_id.slice(0, 8)}…`}</span>
              <span className="hidden text-xs tabular-nums text-muted-foreground md:block">{r.inflight} in flight</span>
              <span className="hidden text-xs tabular-nums text-muted-foreground md:block">{r.total_dispatched.toLocaleString()} sent</span>
              <span className={cn("hidden text-xs tabular-nums md:block", r.consecutive_429s > 0 ? "text-warning" : "text-muted-foreground")}>{r.consecutive_429s} rate limits in a row</span>
              <span className={cn("rounded-full px-2 py-0.5 text-xs font-medium", r.blocked ? "bg-destructive/15 text-destructive" : "bg-success/15 text-success")}>
                {r.blocked ? `blocked ${r.blocked_for_s} s` : "ok"}
              </span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

export function LiveCompact({ shown = 3 }: { shown?: number }) {
  const { stats: d, rows, total, exact, running, loading } = useLive();
  const dir = useUserDirectory();
  const now = useNow();
  const who = (id: string) => {
    const u = dir.data?.get(id);
    return u?.email || u?.display_name || (id ? (id.length > 14 ? `${id.slice(0, 12)}…` : id) : "unknown user");
  };
  const figures: { label: string; title: string; value: string; tone?: string }[] = [
    { label: "running", title: "Calls in progress", value: running !== undefined ? String(running) : "—", tone: running ? "text-primary" : undefined },
    { label: "calls / min", title: "Calls answered in the last 60 s", value: d ? String(d.requests) : "—" },
    { label: "errors", title: "Calls that failed in the last 60 s", value: d ? String(d.errors) : "—", tone: d && d.errors > 0 ? "text-destructive" : undefined },
  ];
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      <div className="grid shrink-0 grid-cols-3 gap-2">
        {figures.map((f) => (
          <div key={f.label} role="group" aria-label={f.label} title={f.title} className="rounded-md border border-border/40 bg-background/40 px-3 py-2">
            <div className={cn("text-lg font-semibold tabular-nums", f.tone)}>{f.value}</div>
            <div className="truncate text-xs text-muted-foreground">{f.label}</div>
          </div>
        ))}
      </div>
      {loading ? null : rows.length === 0 ? (
        <p className="text-xs text-muted-foreground">
          Nobody is working right now.{d?.last_event_at ? ` Last call ${ago(now, d.last_event_at)}.` : ""}
        </p>
      ) : (
        <ul aria-label="Working now" className="min-h-0 divide-y divide-border overflow-hidden rounded-md border border-border">
          {rows.slice(0, shown).map((s) => {
            const busy = s.running > 0;
            return (
              <li key={s.session_id} data-running={busy || undefined}>
                <Link to={`/sessions/${encodeURIComponent(s.session_id)}`} className="grid grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-3 px-3 py-2 hover:bg-muted/40">
                  <span className={cn("inline-flex h-2 w-2 rounded-full", busy ? "bg-success" : "bg-primary")} />
                  <span className="min-w-0">
                    <span className="block truncate text-sm">{who(s.user_id)}</span>
                    <span className="block truncate font-mono text-xs text-muted-foreground">{s.app_id || "—"} · {busy ? `running ${dur(secs(now, s.running_since))}` : ago(now, s.last_call_at)}</span>
                  </span>
                  <span className="text-sm tabular-nums">{usd(s.cost_usd)}</span>
                </Link>
              </li>
            );
          })}
        </ul>
      )}
      {(total ?? rows.length) > shown && (
        <Link to="/sessions" className="text-xs text-muted-foreground hover:text-foreground hover:underline">
          {exact ? "" : "about "}{total} working · see all
        </Link>
      )}
    </div>
  );
}
