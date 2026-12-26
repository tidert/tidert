import { useMemo, useState, type ReactNode } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { AlertTriangle, CheckCircle2, Lock, RefreshCw, RotateCcw, Send, XCircle } from "lucide-react";
import { PageContainer, SectionHeader, StatCard } from "@/components/admin/Primitives";
import { SearchPicker } from "@/components/admin/SearchPicker";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { toast } from "@/components/ui/use-toast";
import { cn } from "@/lib/utils";
import { useRuntimeSettings, useUpdateRuntimeSetting, type RuntimeFlag, type SensitiveFlag } from "@/lib/api/settings";
import { useDiagQuickChat, useDiagRefreshCache, useDiagSystem, type DiagQuickChatResult, type DiagRefreshResult } from "@/lib/api/diag";
import { useModels, useRoutes } from "@/lib/api/config";
import { useReopenSetup } from "@/lib/api/setup";
import { dur, exactMs } from "@/lib/traces/format";

const GROUPS: Record<string, { title: string; blurb: string }> = {
  pricing: { title: "Pricing", blurb: "What your users pay on top of what the providers charge. A model can set its own on the Models page." },
  cache: { title: "Response cache", blurb: "Kept in memory on each instance. A hit answers with X-Runtime-Cache: hit and costs nothing upstream." },
  core: { title: "Connections", blurb: "Set by environment variables when the gateway starts. Shown here without their secrets." },
};

const TABS = [
  { id: "general", label: "General" },
  { id: "diagnostics", label: "Diagnostics" },
] as const;

export default function SettingsPage() {
  const [params, setParams] = useSearchParams();
  const tab = params.get("tab") === "diagnostics" ? "diagnostics" : "general";
  const setTab = (id: string) => {
    const next = new URLSearchParams();
    if (id !== "general") next.set("tab", id);
    setParams(next, { replace: true });
  };
  return (
    <PageContainer>
      <SectionHeader
        docs={tab === "diagnostics" ? "operate#diagnostics" : "operate#settings"}
        title="Settings"
        description={tab === "diagnostics" ? "Is this gateway healthy, and does a model answer?" : "Saved in the database and applied at once, on every instance, without a restart."}
      />
      <div role="tablist" aria-label="Settings views" className="mb-4 flex gap-5 border-b border-border">
        {TABS.map((t) => (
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
      {tab === "diagnostics" ? <DiagnosticsPanel /> : <GeneralPanel />}
    </PageContainer>
  );
}

function Panel({ title, blurb, action, children }: { title: string; blurb?: string; action?: ReactNode; children: ReactNode }) {
  return (
    <section className="surface rounded-xl p-5">
      <header className="mb-4 flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <h2 className="text-base font-semibold tracking-tight">{title}</h2>
          {blurb && <p className="mt-1 text-sm text-muted-foreground">{blurb}</p>}
        </div>
        {action}
      </header>
      {children}
    </section>
  );
}

function LoadError({ error, retry }: { error: unknown; retry: () => void }) {
  return (
    <div role="alert" className="surface flex flex-wrap items-center justify-between gap-3 rounded-xl p-4 text-sm">
      <span className="flex items-center gap-2 text-destructive">
        <AlertTriangle className="h-4 w-4" />
        {(error as Error)?.message || "The gateway did not answer."}
      </span>
      <Button size="sm" variant="outline" onClick={retry}>Try again</Button>
    </div>
  );
}

function GeneralPanel() {
  const settings = useRuntimeSettings();
  const groups = useMemo(() => {
    const out: { id: string; flags: RuntimeFlag[]; sensitive: SensitiveFlag[] }[] = [];
    const at = (id: string) => {
      let g = out.find((x) => x.id === id);
      if (!g) out.push((g = { id, flags: [], sensitive: [] }));
      return g;
    };
    for (const f of settings.data?.flags ?? []) at(f.group).flags.push(f);
    for (const s of settings.data?.sensitive ?? []) at(s.group).sensitive.push(s);
    return out;
  }, [settings.data]);

  if (settings.error) return <LoadError error={settings.error} retry={() => settings.refetch()} />;
  if (settings.isLoading) {
    return (
      <div className="space-y-4" aria-busy="true">
        {[0, 1].map((i) => <div key={i} className="surface h-32 animate-pulse rounded-xl" />)}
      </div>
    );
  }
  return (
    <div className="space-y-4">
      {groups.map((g) => (
        <Panel key={g.id} title={GROUPS[g.id]?.title ?? g.id} blurb={GROUPS[g.id]?.blurb}>
          <div className="divide-y divide-border/60">
            {g.flags.map((f) => <FlagRow key={`${f.key}:${String(f.value)}`} flag={f} />)}
            {g.sensitive.map((s) => <SensitiveRow key={s.key} flag={s} />)}
          </div>
        </Panel>
      ))}
      <SetupPanel />
    </div>
  );
}

function SetupPanel() {
  const reopen = useReopenSetup();
  const navigate = useNavigate();
  return (
    <Panel
      title="Setup"
      blurb="Walk through the first-launch steps again: a provider, its key and its models. What is already set stays."
      action={
        <Button
          size="sm"
          variant="outline"
          disabled={reopen.isPending}
          className="gap-1.5"
          onClick={async () => {
            try {
              await reopen.mutateAsync();
              navigate("/setup");
            } catch (exc) {
              toast({ title: "The setup did not open", description: (exc as Error).message, variant: "destructive" });
            }
          }}
        >
          <RotateCcw className="h-3.5 w-3.5" /> Run setup again
        </Button>
      }
    >
      {null}
    </Panel>
  );
}

export function checkDraft(flag: RuntimeFlag, draft: string): string {
  if (flag.kind !== "int" && flag.kind !== "float") return "";
  if (draft.trim() === "") return "Enter a number.";
  const n = Number(draft);
  if (!Number.isFinite(n)) return "Enter a number.";
  if (flag.kind === "int" && !Number.isInteger(n)) return "Enter a whole number.";
  if (flag.min != null && n < flag.min) return `At least ${flag.min}.`;
  if (flag.max != null && n > flag.max) return `At most ${flag.max}.`;
  return "";
}

function FlagRow({ flag }: { flag: RuntimeFlag }) {
  const update = useUpdateRuntimeSetting();
  const [draft, setDraft] = useState(String(flag.value ?? ""));
  const numeric = flag.kind === "int" || flag.kind === "float";
  const problem = checkDraft(flag, draft);
  const dirty = flag.kind !== "bool" && draft !== String(flag.value ?? "");

  const save = async (value: RuntimeFlag["value"]) => {
    try {
      await update.mutateAsync({ key: flag.key, value });
      toast({ title: "Saved", description: `${flag.label}: ${String(value)}` });
    } catch (e) {
      toast({ title: "Not saved", description: (e as Error).message || "The gateway refused the value.", variant: "destructive" });
    }
  };

  return (
    <div className="flex flex-col gap-3 py-4 first:pt-0 last:pb-0 md:flex-row md:items-start md:justify-between">
      <div className="min-w-0 md:max-w-xl">
        <Label htmlFor={flag.key} className="text-sm font-medium">{flag.label}</Label>
        <p className="mt-0.5 text-sm text-muted-foreground">{flag.description}</p>
        <p className="mt-1 text-xs text-muted-foreground">
          <code>{flag.key}</code>
          {numeric && flag.min != null && flag.max != null && <> · from {flag.min} to {flag.max}</>}
        </p>
      </div>
      <div className="flex shrink-0 flex-col items-start gap-1 md:items-end">
        {flag.kind === "bool" ? (
          <Switch id={flag.key} checked={!!flag.value} disabled={update.isPending} onCheckedChange={(c) => save(c)} />
        ) : (
          <div className="flex items-center gap-1.5">
            <Input
              id={flag.key}
              inputMode={numeric ? "decimal" : undefined}
              value={draft}
              aria-invalid={!!problem}
              onChange={(e) => setDraft(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && dirty && !problem) save(numeric ? Number(draft) : draft);
              }}
              className="h-9 w-36 tabular-nums"
            />
            {dirty && (
              <>
                <Button size="icon" variant="ghost" aria-label="Undo" className="h-9 w-9" onClick={() => setDraft(String(flag.value ?? ""))}>
                  <RotateCcw className="h-4 w-4" />
                </Button>
                <Button size="sm" className="h-9" disabled={!!problem || update.isPending} onClick={() => save(numeric ? Number(draft) : draft)}>
                  Save
                </Button>
              </>
            )}
          </div>
        )}
        {problem && <p className="text-xs text-destructive">{problem}</p>}
      </div>
    </div>
  );
}

function SensitiveRow({ flag }: { flag: SensitiveFlag }) {
  return (
    <div className="flex flex-col gap-2 py-4 first:pt-0 last:pb-0 md:flex-row md:items-start md:justify-between">
      <div className="min-w-0 md:max-w-xl">
        <div className="text-sm font-medium">{flag.label}</div>
        <p className="mt-0.5 text-sm text-muted-foreground">{flag.description}</p>
      </div>
      <div className="flex shrink-0 items-center gap-2 text-sm">
        <Lock className="h-3.5 w-3.5 text-muted-foreground" />
        {flag.configured ? <code className="text-muted-foreground">{flag.preview}</code> : <span className="text-muted-foreground">Not set</span>}
      </div>
    </div>
  );
}

export function uptime(s: number): string {
  const d = Math.floor(s / 86400), h = Math.floor((s % 86400) / 3600), m = Math.floor((s % 3600) / 60);
  if (d > 0) return `${d} d ${h} h`;
  if (h > 0) return `${h} h ${m} min`;
  if (m > 0) return `${m} min`;
  return `${s} s`;
}

function DiagnosticsPanel() {
  const sys = useDiagSystem();
  const d = sys.data;
  const failing = (d?.checks ?? []).filter((c) => !c.ok);
  return (
    <div className="space-y-4">
      {sys.error ? (
        <LoadError error={sys.error} retry={() => sys.refetch()} />
      ) : (
        <>
          <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
            <StatCard label="Health" value={!d ? "…" : failing.length ? `${failing.length} problem${failing.length > 1 ? "s" : ""}` : "OK"} accent={failing.length ? "destructive" : undefined} hint={d ? `Checked at ${new Date(d.now_utc).toLocaleTimeString()}` : undefined} />
            <StatCard label="Up for" value={d ? uptime(d.uptime_s) : "…"} hint={d?.instance ? `Instance ${d.instance}` : undefined} />
            <StatCard label="Database" value={d?.db_latency_ms != null ? `${d.db_latency_ms} ms` : "…"} hint={d?.database} accent={d && !d.db_ok ? "destructive" : undefined} />
            <StatCard label="Memory" value={d?.rss_mb != null ? `${Math.round(d.rss_mb)} MB` : "…"} hint={d?.cpu_percent != null ? `CPU ${d.cpu_percent.toFixed(1)} %` : undefined} />
          </div>
          <Panel title="Checks" blurb="Refreshed every 10 seconds.">
            <ul className="divide-y divide-border/60">
              {(d?.checks ?? []).map((c) => (
                <li key={c.name} className="flex items-start gap-3 py-2.5 first:pt-0 last:pb-0 text-sm">
                  {c.ok ? <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-success" aria-label="OK" /> : <XCircle className="mt-0.5 h-4 w-4 shrink-0 text-destructive" aria-label="Failing" />}
                  <span className="w-28 shrink-0 font-medium capitalize">{c.name}</span>
                  <span className="min-w-0 break-words text-muted-foreground">{c.detail}</span>
                </li>
              ))}
            </ul>
            {d && (
              <div className="mt-4 flex flex-wrap gap-x-5 gap-y-1 border-t border-border/60 pt-3 text-xs text-muted-foreground">
                <Link className="hover:text-foreground" to="/providers">{d.providers_count} providers</Link>
                <Link className="hover:text-foreground" to="/models">{d.models_count} models</Link>
                <Link className="hover:text-foreground" to="/credentials">{d.credentials_count} keys</Link>
                <Link className="hover:text-foreground" to="/routing">{d.routes_count} routes</Link>
                <span>{d.plans_count} plans</span>
                {d.goroutines != null && <span>{d.goroutines} goroutines</span>}
                {d.go_version && <span>{d.go_version}</span>}
                {d.revision && <span>Build {d.revision.slice(0, 12)}{d.modified ? " (modified)" : ""}</span>}
                <span>PID {d.worker_pid}</span>
              </div>
            )}
          </Panel>
        </>
      )}
      <ReloadPanel />
      <TestCallPanel />
    </div>
  );
}

const RELOADED: [keyof DiagRefreshResult["cache"], string][] = [
  ["providers", "providers"],
  ["models", "models"],
  ["credentials", "keys"],
  ["routes", "routes"],
  ["plans", "plans"],
];

function ReloadPanel() {
  const reload = useDiagRefreshCache();
  const r = reload.data;
  return (
    <Panel
      title="Reload configuration"
      blurb="Drops the cached providers, keys, models, routes, plans and settings of this instance and reads them again from the database. Every instance also does this on its own every 30 seconds."
      action={
        <Button size="sm" variant="outline" disabled={reload.isPending} onClick={() => reload.mutate()} className="gap-1.5">
          <RefreshCw className={cn("h-3.5 w-3.5", reload.isPending && "animate-spin")} />
          Reload
        </Button>
      }
    >
      {reload.error && <p role="alert" className="text-sm text-destructive">{(reload.error as Error).message}</p>}
      {r && (
        <div className="space-y-2 text-sm" role="status">
          <p className={r.ok ? "text-success" : "text-destructive"}>
            {r.ok ? `Reloaded in ${dur(exactMs(r))}` : "Reloaded with errors"}
            {r.instance && <span className="text-muted-foreground"> on instance {r.instance}</span>}
          </p>
          <p className="text-muted-foreground">
            {RELOADED.filter(([k]) => r.cache[k] != null).map(([k, label]) => `${r.cache[k]} ${label}`).join(" · ")}
          </p>
          {Object.entries(r.failed ?? {}).map(([k, msg]) => (
            <p key={k} className="text-destructive">{k}: {msg}</p>
          ))}
        </div>
      )}
    </Panel>
  );
}

const ANY_ROUTE = "__any__";

function TestCallPanel() {
  const models = useModels();
  const routes = useRoutes();
  const chat = useDiagQuickChat();
  const [model, setModel] = useState("");
  const [route, setRoute] = useState(ANY_ROUTE);
  const [system, setSystem] = useState("");
  const [message, setMessage] = useState("Reply with the single word OK.");
  const [maxTokens, setMaxTokens] = useState("64");
  const [temperature, setTemperature] = useState("");

  const options = useMemo(
    () => (models.data?.rows ?? []).filter((m) => m.kind === "chat").map((m) => ({ value: m.alias, label: `${m.alias} · ${m.provider_slug}` })),
    [models.data],
  );
  const modelRoutes = useMemo(
    () => (routes.data?.rows ?? []).filter((r) => r.model_alias === model).sort((a, b) => a.priority - b.priority),
    [routes.data, model],
  );

  const maxN = Number(maxTokens);
  const tempN = temperature.trim() === "" ? undefined : Number(temperature);
  const problem =
    !model ? "Pick a model."
    : !message.trim() ? "Write a message."
    : !Number.isInteger(maxN) || maxN < 1 || maxN > 4000 ? "Max tokens: a whole number from 1 to 4000."
    : tempN != null && (!Number.isFinite(tempN) || tempN < 0 || tempN > 2) ? "Temperature: from 0 to 2, or empty."
    : "";

  const send = () =>
    chat.mutate({
      ...(route === ANY_ROUTE ? { model } : { route_id: route }),
      message,
      ...(system.trim() ? { system } : {}),
      max_tokens: maxN,
      ...(tempN != null ? { temperature: tempN } : {}),
    });

  return (
    <Panel
      title="Test a call"
      blurb="Sends one chat call straight to a provider, without quotas, failover or the response cache, so you see exactly what that provider answers. The provider bills it, so it is recorded in Usage under your account, as kind diagnostic."
    >
      <div className="grid gap-4 lg:grid-cols-2">
        <div className="space-y-3">
          <div className="flex flex-wrap gap-3">
            <SearchPicker label="Model" placeholder={models.isLoading ? "Loading…" : options.length ? "Pick a model" : "No chat model yet"} options={options} value={model} onSelect={(v) => { setModel(v); setRoute(ANY_ROUTE); }} width="w-64" />
            <div className="flex flex-col gap-1">
              <span className="text-xs font-medium text-muted-foreground">Route</span>
              <Select value={route} onValueChange={setRoute} disabled={!model}>
                <SelectTrigger className="h-[34px] w-64 text-xs" aria-label="Route"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value={ANY_ROUTE}>First route by priority</SelectItem>
                  {modelRoutes.map((r) => (
                    <SelectItem key={r.id} value={r.id}>
                      #{r.priority} {r.provider_slug}{r.credential_label ? ` · ${r.credential_label}` : ""}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="diag-system" className="text-xs font-medium text-muted-foreground">System prompt (optional)</Label>
            <Textarea id="diag-system" rows={2} value={system} onChange={(e) => setSystem(e.target.value)} />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="diag-message" className="text-xs font-medium text-muted-foreground">Message</Label>
            <Textarea id="diag-message" rows={3} value={message} onChange={(e) => setMessage(e.target.value)} />
          </div>
          <div className="flex flex-wrap items-end gap-3">
            <div className="space-y-1.5">
              <Label htmlFor="diag-max" className="text-xs font-medium text-muted-foreground">Max tokens</Label>
              <Input id="diag-max" inputMode="numeric" value={maxTokens} onChange={(e) => setMaxTokens(e.target.value)} className="h-9 w-28 tabular-nums" />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="diag-temp" className="text-xs font-medium text-muted-foreground">Temperature</Label>
              <Input id="diag-temp" inputMode="decimal" placeholder="Model default" value={temperature} onChange={(e) => setTemperature(e.target.value)} className="h-9 w-32 tabular-nums" />
            </div>
            <Button className="h-9 gap-1.5" disabled={!!problem || chat.isPending} onClick={send}>
              <Send className="h-3.5 w-3.5" />
              {chat.isPending ? "Sending…" : "Send"}
            </Button>
          </div>
          {problem && model && <p className="text-xs font-medium text-muted-foreground">{problem}</p>}
        </div>
        <div className="min-w-0">
          {chat.error ? (
            <p role="alert" className="text-sm text-destructive">{(chat.error as Error).message}</p>
          ) : chat.data ? (
            <CallResult r={chat.data} />
          ) : (
            <p className="text-sm text-muted-foreground">The answer, its speed, its tokens and its cost appear here.</p>
          )}
        </div>
      </div>
    </Panel>
  );
}

export function money(v: number): string {
  if (v === 0) return "$0";
  return "$" + v.toLocaleString(undefined, { maximumSignificantDigits: 2 });
}

function CallResult({ r }: { r: DiagQuickChatResult }) {
  const [raw, setRaw] = useState(false);
  return (
    <div className="space-y-3 text-sm" role="status">
      <p className={cn("flex items-center gap-2 font-medium", r.ok ? "text-success" : "text-destructive")}>
        {r.ok ? <CheckCircle2 className="h-4 w-4" /> : <XCircle className="h-4 w-4" />}
        {r.ok ? `Answered in ${dur(exactMs(r))}` : r.error_class === "connection" ? "Could not reach the provider" : r.upstream_status ? `The provider answered HTTP ${r.upstream_status}` : "Failed"}
      </p>
      <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-muted-foreground">
        <dt>Provider</dt><dd className="min-w-0 break-words text-foreground">{r.provider || "—"}</dd>
        <dt>Provider model</dt><dd className="min-w-0 break-words text-foreground">{r.real_model || "—"}</dd>
        <dt>Key</dt><dd className="min-w-0 break-words text-foreground">{r.credential_label || "—"}</dd>
        {r.ok && (
          <>
            <dt>Tokens</dt><dd className="text-foreground tabular-nums">{r.input_tokens ?? 0} in · {r.output_tokens ?? 0} out</dd>
            <dt>List price</dt><dd className="text-foreground tabular-nums">{r.cost_usd != null ? money(r.cost_usd) : "—"}</dd>
          </>
        )}
      </dl>
      {r.error && <p className="whitespace-pre-wrap break-words rounded-lg bg-destructive/10 p-3 text-destructive">{r.error}</p>}
      {r.ok && <p className="whitespace-pre-wrap break-words rounded-lg bg-muted/50 p-3">{r.response_preview || <span className="text-muted-foreground">Empty answer</span>}</p>}
      {r.raw_response != null && (
        <div>
          <button type="button" className="text-xs text-muted-foreground hover:text-foreground" onClick={() => setRaw(!raw)} aria-expanded={raw}>
            {raw ? "Hide" : "Show"} the raw response
          </button>
          {raw && <pre className="mt-2 max-h-72 overflow-auto rounded-lg bg-muted/50 p-3 text-xs">{JSON.stringify(r.raw_response, null, 2)}</pre>}
        </div>
      )}
    </div>
  );
}
