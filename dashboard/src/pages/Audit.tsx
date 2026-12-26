import { Fragment, useEffect, useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { ChevronRight, Fingerprint, History, KeyRound, Search, ShieldAlert, ShieldCheck, Users, X } from "lucide-react";
import { PageContainer, SectionHeader } from "@/components/admin/Primitives";
import { ExportButton } from "@/components/admin/ExportButton";
import { GetStarted } from "@/components/admin/GetStarted";
import { SearchPicker } from "@/components/admin/SearchPicker";
import { PeriodControl } from "@/components/admin/PeriodControl";
import { Pager } from "@/components/admin/Pager";
import { UserCell } from "@/components/admin/UserCell";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";
import { TableScroll } from "@/components/ui/table-scroll";
import { useAuditLog, useAuditSummary, type AuditEntry } from "@/lib/api/audit";
import { useAuditTimeline } from "@/lib/api/usage";
import { usePeriod } from "@/lib/period";
import { ago, useNow } from "@/lib/now";
import { cn } from "@/lib/utils";

const PAGE = 50;

const KIND: Record<string, string> = {
  admin_key: "admin key",
  local_session: "console session",
  access: "signed in",
  api_key: "API key",
};

export function action(e: Pick<AuditEntry, "method" | "route" | "path" | "status">): string {
  const ok = e.status >= 200 && e.status < 300;
  const segs = (e.route || e.path).split("/").filter(Boolean);
  const last = segs[segs.length - 1] ?? "";
  const afterParam = segs.length > 1 && !last.startsWith("{") && segs.slice(0, -1).some((s) => s.startsWith("{"));
  const verb = e.method === "POST" && afterParam ? last.replace(/[-_]/g, " ").toLowerCase() : e.method === "DELETE" ? "delete" : e.method === "PUT" || e.method === "PATCH" ? "change" : "add";
  if (!ok) return `Tried to ${verb}`;
  const done: Record<string, string> = { delete: "Deleted", change: "Changed", add: "Added" };
  return done[verb] ?? verb.replace(/^./, (c) => c.toUpperCase());
}

export function outcome(status: number): { label: string; ok: boolean } {
  if (status >= 200 && status < 300) return { label: "Done", ok: true };
  if (status === 401) return { label: "Not signed in", ok: false };
  if (status === 403) return { label: "Not allowed", ok: false };
  if (status === 404) return { label: "Not found", ok: false };
  if (status === 409) return { label: "Conflict", ok: false };
  if (status === 422 || status === 400) return { label: "Invalid", ok: false };
  if (status === 429) return { label: "Rate limited", ok: false };
  if (status >= 500) return { label: "Failed", ok: false };
  return { label: `Refused`, ok: false };
}

function when(iso: string): string {
  return new Date(iso).toLocaleString([], { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

function Who({ e }: { e: AuditEntry }) {
  if (!e.actor_id) return <span className="text-muted-foreground">unknown caller</span>;
  return (
    <span className="flex min-w-0 items-center gap-1.5">
      <span className="truncate">{e.actor_email || (e.actor_id === "admin" ? "admin" : <UserCell user_id={e.actor_id} variant="email" />)}</span>
      {e.actor_kind && <span className="shrink-0 rounded bg-muted px-1 py-px text-[10px] text-muted-foreground">{KIND[e.actor_kind] ?? e.actor_kind}</span>}
    </span>
  );
}

export default function Audit() {
  const control = usePeriod("30d");
  const period = control.period;
  const [params, setParams] = useSearchParams();
  const tab = params.get("tab") === "plans" ? "plans" : "changes";
  const setTab = (t: string) => {
    const next = new URLSearchParams(params);
    if (t === "changes") next.delete("tab");
    else next.set("tab", t);
    setParams(next, { replace: true });
  };

  return (
    <PageContainer>
      <SectionHeader
        docs="operate#audit"
        title="Audit"
        description="Every change made to the gateway: who, what, when, from where, and whether it went through."
        action={<PeriodControl control={control} />}
      />
      <div role="tablist" aria-label="Audit views" className="mb-4 flex gap-5 border-b border-border">
        {[
          { id: "changes", label: "Changes" },
          { id: "plans", label: "Plan changes" },
        ].map((t) => (
          <button
            key={t.id}
            type="button"
            role="tab"
            aria-selected={tab === t.id}
            onClick={() => setTab(t.id)}
            className={cn("-mb-px border-b-2 pb-2 text-sm transition-colors", tab === t.id ? "border-foreground font-medium text-foreground" : "border-transparent text-muted-foreground hover:text-foreground")}
          >
            {t.label}
          </button>
        ))}
      </div>
      {tab === "changes" ? <Changes period={period} /> : <PlanChanges days={period.days} />}
    </PageContainer>
  );
}

function Changes({ period }: { period: ReturnType<typeof usePeriod>["period"] }) {
  const [text, setText] = useState("");
  const [q, setQ] = useState("");
  const [actor, setActor] = useState("");
  const [target, setTarget] = useState("");
  const [failed, setFailed] = useState(false);
  const [cursors, setCursors] = useState<string[]>([""]);
  const [open, setOpen] = useState<number | null>(null);
  const now = useNow(30_000);
  useEffect(() => {
    const t = setTimeout(() => setQ(text.trim()), 300);
    return () => clearTimeout(t);
  }, [text]);
  const key = `${period.label}|${q}|${actor}|${target}|${failed}`;
  useEffect(() => setCursors([""]), [key]);

  const summary = useAuditSummary(period.span);
  const log = useAuditLog(period.span, { actor: actor || undefined, targetKind: target || undefined, q: q || undefined, failed, cursor: cursors[cursors.length - 1] || undefined }, PAGE);
  const entries = log.data?.entries ?? [];
  const actorOptions = useMemo(() => (summary.data?.actors ?? []).filter((a) => a.value).map((a) => ({ value: a.value, label: `${a.label || a.value} · ${a.n}` })), [summary.data]);
  const targetOptions = useMemo(() => (summary.data?.targets ?? []).map((t) => ({ value: t.value, label: `${t.value} · ${t.n}` })), [summary.data]);
  const filtered = !!(q || actor || target || failed);
  const empty = summary.isSuccess && summary.data.total === 0;

  if (empty && !filtered) {
    return (
      <GetStarted
        icon={History}
        title={`No change in ${period.id === "custom" ? period.label : `the ${period.label}`}`}
        description="Every change made through the console or the admin API is written here: keys, credentials, models, routes, plans, limits, top-ups. Changes made before this log existed are not in it."
        docs="operate#audit"
        features={[
          { icon: Users, title: "Who did it", text: "The account or the key, and the address it came from." },
          { icon: Fingerprint, title: "What changed", text: "The object, its id and the fields that were sent. Values are never stored." },
          { icon: ShieldAlert, title: "What was refused", text: "Attempts without the right key or role are kept too." },
          { icon: KeyRound, title: "Kept for good", text: "Entries are only ever added, never edited." },
        ]}
      />
    );
  }

  return (
    <>
      <div className="mb-3 flex flex-wrap items-end gap-2">
        <div className="flex min-w-[220px] max-w-md flex-1 flex-col gap-1">
          <label htmlFor="audit-text" className="text-xs font-medium text-muted-foreground">search</label>
          <div className="relative">
            <Search className="absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
            <Input id="audit-text" placeholder="path, account or field…" value={text} onChange={(e) => setText(e.target.value)} className="h-[34px] pl-7 pr-8 font-mono text-xs" />
            {text && (
              <Button variant="ghost" size="sm" onClick={() => setText("")} className="absolute right-1 top-1/2 h-7 w-7 -translate-y-1/2 p-0" aria-label="Clear the search">
                <X className="h-3 w-3" />
              </Button>
            )}
          </div>
        </div>
        <SearchPicker label="who" placeholder="Anyone" options={actorOptions} value={actor} onSelect={setActor} />
        <SearchPicker label="object" placeholder="Any object" options={targetOptions} value={target} onSelect={setTarget} />
        <div className="flex flex-col gap-1">
          <span aria-hidden className="text-xs font-medium text-muted-foreground">result</span>
          <Button variant={failed ? "default" : "outline"} aria-pressed={failed} onClick={() => setFailed(!failed)} className="h-[34px] gap-1 px-3 font-mono text-xs font-normal">
            <ShieldAlert className="h-3 w-3" />
            Refused only
          </Button>
        </div>
        <div className="ml-auto flex items-center gap-3 self-center text-xs text-muted-foreground">
          {summary.data && (
            <span className="tabular-nums">
              {summary.data.total.toLocaleString()} change{summary.data.total === 1 ? "" : "s"}
              {summary.data.failed > 0 && <span className="text-destructive"> · {summary.data.failed.toLocaleString()} refused</span>}
            </span>
          )}
          <ExportButton
            rows={entries.map((e) => ({ ...e, fields: e.fields.join(" ") }))}
            filename={`audit-${period.days}d`}
            columns={[
              { key: "at", label: "at" },
              { key: "actor_id", label: "actor_id" },
              { key: "actor_email", label: "actor_email" },
              { key: "actor_kind", label: "actor_kind" },
              { key: "method", label: "method" },
              { key: "path", label: "path" },
              { key: "route", label: "route" },
              { key: "target_kind", label: "object" },
              { key: "target_id", label: "object_id" },
              { key: "fields", label: "fields" },
              { key: "status", label: "status" },
              { key: "ip", label: "ip" },
              { key: "user_agent", label: "user_agent" },
              { key: "instance_id", label: "instance" },
            ]}
          />
        </div>
      </div>

      {log.error ? (
        <div role="alert" className="rounded-xl border border-destructive/30 bg-destructive/5 p-4 text-sm text-destructive">{(log.error as Error).message}</div>
      ) : log.isLoading ? (
        <div className="space-y-2">{Array.from({ length: 8 }).map((_, i) => <div key={i} className="h-10 animate-pulse rounded-md bg-muted/40" />)}</div>
      ) : entries.length === 0 ? (
        <p className="rounded-xl border border-dashed border-border py-8 text-center text-sm text-muted-foreground">No change matches these filters.</p>
      ) : (
        <div className="overflow-hidden rounded-xl border border-border bg-card">
          <TableScroll surface={false} maxHeight="640px">
            <table className="w-full text-sm">
              <thead className="sticky top-0 z-10 bg-card/95 text-left text-xs text-muted-foreground backdrop-blur">
                <tr className="border-b border-border">
                  <th className="w-6 px-2 py-2" />
                  <th className="px-3 py-2 font-normal">When</th>
                  <th className="px-3 py-2 font-normal">Who</th>
                  <th className="px-3 py-2 font-normal">What</th>
                  <th className="px-3 py-2 font-normal">Fields sent</th>
                  <th className="px-3 py-2 font-normal">Result</th>
                  <th className="px-3 py-2 font-normal">From</th>
                </tr>
              </thead>
              <tbody>
                {entries.map((e) => {
                  const o = outcome(e.status);
                  const isOpen = open === e.id;
                  return (
                    <Fragment key={e.id}>
                      <tr
                        onClick={() => setOpen(isOpen ? null : e.id)}
                        aria-expanded={isOpen}
                        className={cn("cursor-pointer border-b border-border/60 hover:bg-muted/40", isOpen && "bg-muted/30")}
                      >
                        <td className="px-2 py-2 text-muted-foreground"><ChevronRight className={cn("h-3.5 w-3.5 transition-transform", isOpen && "rotate-90")} /></td>
                        <td className="whitespace-nowrap px-3 py-2 tabular-nums text-muted-foreground" title={when(e.at)}>{ago(now, e.at)}</td>
                        <td className="max-w-[240px] px-3 py-2"><Who e={e} /></td>
                        <td className="px-3 py-2">
                          <span className="font-medium">{action(e)}</span>{" "}
                          <span className="text-muted-foreground">{e.target_kind || e.path}</span>
                          {e.target_id && " "}
                          {e.target_id && <span className="ml-1 font-mono text-xs">{e.target_id.length > 24 ? `${e.target_id.slice(0, 22)}…` : e.target_id}</span>}
                        </td>
                        <td className="px-3 py-2">
                          <span className="flex flex-wrap gap-1">
                            {e.fields.slice(0, 4).map((f) => <span key={f} className="rounded bg-muted px-1.5 py-px font-mono text-[11px] text-muted-foreground">{f}</span>)}
                            {e.fields.length > 4 && <span className="text-[11px] text-muted-foreground">+{e.fields.length - 4}</span>}
                            {e.fields.length === 0 && <span className="text-muted-foreground">—</span>}
                          </span>
                        </td>
                        <td className="whitespace-nowrap px-3 py-2">
                          <span className={cn("inline-flex items-center gap-1 text-xs", o.ok ? "text-success" : "text-destructive")}>
                            {o.ok ? <ShieldCheck className="h-3.5 w-3.5" /> : <ShieldAlert className="h-3.5 w-3.5" />}
                            {o.label}{" "}
                            <span className="tabular-nums text-muted-foreground">{e.status}</span>
                          </span>
                        </td>
                        <td className="whitespace-nowrap px-3 py-2 font-mono text-xs text-muted-foreground">{e.ip || "—"}</td>
                      </tr>
                      {isOpen && (
                        <tr className="border-b border-border/60 bg-muted/20">
                          <td />
                          <td colSpan={6} className="px-3 py-3">
                            <dl className="grid gap-x-6 gap-y-1.5 text-xs sm:grid-cols-[auto_1fr]">
                              <dt className="text-muted-foreground">Request</dt><dd className="font-mono break-all">{e.method} {e.path}</dd>
                              {e.route && <><dt className="text-muted-foreground">Route</dt><dd className="font-mono">{e.route}</dd></>}
                              <dt className="text-muted-foreground">At</dt><dd className="tabular-nums">{new Date(e.at).toLocaleString()} · took {(e.duration_ns / 1e6).toFixed(1)} ms</dd>
                              <dt className="text-muted-foreground">Account</dt><dd className="font-mono break-all">{e.actor_id || "none"}{e.actor_email ? ` · ${e.actor_email}` : ""}</dd>
                              {e.fields.length > 0 && <><dt className="text-muted-foreground">Fields sent</dt><dd className="font-mono">{e.fields.join(", ")}</dd></>}
                              {e.user_agent && <><dt className="text-muted-foreground">Client</dt><dd className="break-all">{e.user_agent}</dd></>}
                              {e.instance_id && <><dt className="text-muted-foreground">Instance</dt><dd className="font-mono">{e.instance_id}</dd></>}
                            </dl>
                          </td>
                        </tr>
                      )}
                    </Fragment>
                  );
                })}
              </tbody>
            </table>
          </TableScroll>
          <div className="px-3 pb-3">
            <Pager
              page={cursors.length}
              hasPrevious={cursors.length > 1}
              hasNext={!!log.data?.next_cursor}
              loading={log.isFetching}
              onPrevious={() => setCursors((c) => c.slice(0, -1))}
              onNext={() => log.data?.next_cursor && setCursors((c) => [...c, log.data!.next_cursor!])}
            />
          </div>
        </div>
      )}
      <p className="mt-3 text-xs text-muted-foreground">Only the names of the fields sent are kept, never their values, so no key or secret reaches this log.</p>
    </>
  );
}

function PlanChanges({ days }: { days: number }) {
  const q = useAuditTimeline({ days, limit: 500, kinds: ["plan_change"] });
  const now = useNow(30_000);
  const events = q.data?.events ?? [];
  if (q.isLoading) return <div className="space-y-2">{Array.from({ length: 6 }).map((_, i) => <div key={i} className="h-10 animate-pulse rounded-md bg-muted/40" />)}</div>;
  if (q.error) return <div role="alert" className="rounded-xl border border-destructive/30 bg-destructive/5 p-4 text-sm text-destructive">{(q.error as Error).message}</div>;
  if (events.length === 0) return <p className="rounded-xl border border-dashed border-border py-8 text-center text-sm text-muted-foreground">No plan change in this period.</p>;
  return (
    <div className="overflow-hidden rounded-xl border border-border bg-card">
      <TableScroll surface={false} maxHeight="640px">
        <table className="w-full text-sm">
          <thead className="sticky top-0 z-10 bg-card/95 text-left text-xs text-muted-foreground backdrop-blur">
            <tr className="border-b border-border">
              <th className="px-3 py-2 font-normal">When</th>
              <th className="px-3 py-2 font-normal">User</th>
              <th className="px-3 py-2 font-normal">Change</th>
              <th className="px-3 py-2 font-normal">By</th>
              <th className="px-3 py-2 font-normal">Reason</th>
            </tr>
          </thead>
          <tbody>
            {events.map((e, i) => (
              <tr key={`${e.ts}-${i}`} className="border-b border-border/60">
                <td className="whitespace-nowrap px-3 py-2 tabular-nums text-muted-foreground" title={e.ts ? when(e.ts) : undefined}>{ago(now, e.ts)}</td>
                <td className="max-w-[240px] truncate px-3 py-2">{e.user_id ? <UserCell user_id={e.user_id} variant="email" /> : "—"}</td>
                <td className="px-3 py-2">{e.summary}</td>
                <td className="px-3 py-2 font-mono text-xs text-muted-foreground">{e.actor_id || "—"}</td>
                <td className="px-3 py-2 text-muted-foreground">{String((e.details as { reason?: string }).reason ?? "") || "—"}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableScroll>
    </div>
  );
}
