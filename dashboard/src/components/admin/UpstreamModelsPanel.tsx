import { useMemo, useState } from "react";
import { AlertTriangle, Copy, Loader2, Plus } from "lucide-react";
import { toast } from "sonner";
import { useModels, useUpstreamModels } from "@/lib/api/config";
import { useAddProviderModels, type AddProviderModelsResult } from "@/lib/api/pricing";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Link } from "react-router-dom";
import { Input } from "@/components/ui/input";

const FRIENDLY_REASONS: Record<string, string> = {
  no_active_credential:
    "No active credential for this provider yet. Add one on the Credentials page.",
  credential_unreadable:
    "Credential is encrypted with a different master key (rotation? wrong env?).",
  bedrock_uses_sigv4:
    "AWS Bedrock requires SigV4-signed requests; not supported by the live fetcher. Manual entry only.",
  vertex_uses_sa_json:
    "Vertex AI uses a service-account JSON; the upstream catalogue isn't a simple GET. Manual entry only.",
  azure_per_deployment:
    "Azure OpenAI exposes models per-deployment, not as a single list. Manual entry only.",
  no_base_url:
    "No base_url configured for this OpenAI-compat provider.",
  non_json:
    "Provider returned a non-JSON response.",
  unexpected_shape:
    "Provider response did not match the expected shape.",
};

export function UpstreamModelsPanel({
  slug,
  enabled = true,
  compact = false,
  onPick,
  canAdd = false,
}: {
  slug: string;
  enabled?: boolean;
  compact?: boolean;
  onPick?: (modelId: string) => void;
  canAdd?: boolean;
}) {
  const q = useUpstreamModels(slug, enabled);
  const existing = useModels();
  const add = useAddProviderModels();
  const [filter, setFilter] = useState("");
  const [chosen, setChosen] = useState<Set<string>>(new Set());
  const [result, setResult] = useState<AddProviderModelsResult | null>(null);
  const taken = useMemo(() => new Set((existing.data?.rows ?? []).map((m) => m.alias)), [existing.data]);

  const rows = q.data?.rows ?? [];
  const reason = q.data?.reason;
  const filtered = useMemo(() => {
    const needle = filter.trim().toLowerCase();
    if (!needle) return rows;
    return rows.filter(
      (m) =>
        m.id.toLowerCase().includes(needle) ||
        (m.display_name ?? "").toLowerCase().includes(needle),
    );
  }, [rows, filter]);

  if (!enabled) {
    return null;
  }

  if (q.isLoading) {
    return (
      <div className="flex items-center gap-2 px-3 py-2 text-xs text-muted-foreground">
        <Loader2 className="h-3 w-3 animate-spin" />
        Loading models from {slug}…
      </div>
    );
  }

  if (q.isError) {
    return (
      <div className="flex items-start gap-2 px-3 py-2 text-xs text-destructive">
        <AlertTriangle className="mt-0.5 h-3 w-3" />
        <span>{(q.error as Error).message}</span>
      </div>
    );
  }

  if (rows.length === 0) {
    return (
      <div className="px-3 py-2 text-xs text-muted-foreground">
        {reason
          ? FRIENDLY_REASONS[reason] ?? `Could not fetch upstream models (${reason}).`
          : "No models returned by this provider."}
      </div>
    );
  }

  const copy = async (id: string) => {
    try {
      await navigator.clipboard.writeText(id);
      toast.success(`Copied “${id}”`);
    } catch {
      toast.error("Clipboard unavailable");
    }
  };

  const toggle = (id: string) =>
    setChosen((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  const addChosen = async () => {
    try {
      const r = await add.mutateAsync({ slug, models: [...chosen] });
      setResult(r);
      setChosen(new Set());
      const priced = r.added.filter((a) => a.priced).length;
      const local = r.added.filter((a) => a.local).length;
      const n = `${r.added.length} model${r.added.length === 1 ? "" : "s"} added`;
      toast.success(local === r.added.length ? `${n}, on this machine` : `${n}, ${priced} with a price from the public lists`);
    } catch (e) {
      toast.error((e as Error).message);
    }
  };

  const containerCls = compact
    ? "flex flex-col gap-1.5 px-2 pt-2 pb-2"
    : "flex flex-col gap-2 px-3 pt-3 pb-3";

  return (
    <div className={containerCls}>
      <div className="flex items-center gap-2">
        <Input
          type="search"
          placeholder={`Filter ${rows.length} models…`}
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
          className="h-8 text-xs"
        />
        <span className="shrink-0 text-xs tabular-nums text-muted-foreground">
          {filter ? `${filtered.length}/${rows.length}` : `${rows.length}`}
        </span>
      </div>
      <div
        className={
          (compact ? "max-h-[180px]" : "max-h-[260px]") +
          " flex flex-col gap-0.5 overflow-y-auto rounded-md border border-border"
        }
      >
        {filtered.map((m) => (
          <div
            key={m.id}
            className="group flex items-center justify-between gap-2 px-2.5 py-1.5 transition-colors hover:bg-secondary/40"
          >
            {canAdd && (
              <Checkbox
                aria-label={`Choose ${m.id}`}
                checked={taken.has(m.id) || chosen.has(m.id)}
                disabled={taken.has(m.id)}
                onCheckedChange={() => toggle(m.id)}
              />
            )}
            <button
              type="button"
              onClick={() => void copy(m.id)}
              className="flex min-w-0 flex-1 flex-col text-left"
              title="Click to copy model id"
            >
              <span className="truncate font-mono text-xs">
                {m.id}
                {canAdd && taken.has(m.id) && <span className="ml-2 font-sans text-muted-foreground">added</span>}
              </span>
              {m.display_name && m.display_name !== m.id && (
                <span className="truncate text-xs text-muted-foreground">
                  {m.display_name}
                </span>
              )}
            </button>
            <div className="flex shrink-0 items-center gap-0.5 opacity-0 transition-opacity group-hover:opacity-100">
              {onPick && !canAdd && (
                <button
                  type="button"
                  onClick={() => onPick(m.id)}
                  className="rounded-md p-1 hover:bg-secondary/60"
                  title="Add as gateway model alias"
                >
                  <Plus className="h-3 w-3" />
                </button>
              )}
              <button
                type="button"
                onClick={() => void copy(m.id)}
                className="rounded-md p-1 hover:bg-secondary/60"
                title="Copy model id"
              >
                <Copy className="h-3 w-3" />
              </button>
            </div>
          </div>
        ))}
        {filtered.length === 0 && (
          <div className="px-2.5 py-2 text-xs text-muted-foreground">
            No model id matches “{filter}”.
          </div>
        )}
      </div>
      {canAdd && (
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" className="h-8" disabled={!chosen.size || add.isPending} onClick={() => void addChosen()}>
            {add.isPending ? "Adding…" : chosen.size ? `Add ${chosen.size} model${chosen.size === 1 ? "" : "s"}` : "Choose models to add"}
          </Button>
          <span className="text-xs text-muted-foreground">Each is added under its own name, routed through every key of this provider, with its price when the public price lists have it.</span>
        </div>
      )}
      {result && (
        <div role="status" className="rounded-md border border-border p-2 text-xs">
          {result.added.map((a) => (
            <div key={a.alias} className="flex flex-wrap gap-x-2">
              <span className="font-mono">{a.alias}</span>
              <span className={a.priced ? "text-success" : a.local ? "text-muted-foreground" : "text-warning"}>
                {a.priced ? "priced" : a.local ? a.reason : `no price yet: ${a.reason ?? "set it on Models"}`}
              </span>
            </div>
          ))}
          {result.skipped.map((s) => (
            <div key={s.model} className="flex flex-wrap gap-x-2 text-muted-foreground">
              <span className="font-mono">{s.model || "(empty)"}</span>
              <span>skipped: {s.reason}</span>
            </div>
          ))}
          {result.added.some((a) => !a.priced && !a.local) && (
            <Link to="/models" className="mt-1 inline-block underline underline-offset-2">Set the missing prices on Models</Link>
          )}
        </div>
      )}
      <p className="text-xs text-muted-foreground">
        {onPick
          ? canAdd ? "Click a row to copy its id · cached 5 min" : "Click + to add as alias · click row to copy · cached 5 min"
          : "Click a row to copy the model id · cached 5 min · live data"}
      </p>
    </div>
  );
}
