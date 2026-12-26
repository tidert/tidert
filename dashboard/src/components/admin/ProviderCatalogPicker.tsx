import { useMemo, useState } from "react";
import { Check, Plus, Search } from "lucide-react";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";
import { useProviderCatalog, type CatalogGroup, type CatalogProvider, FEATURE_LABELS } from "@/lib/api/providerCatalog";

const GROUPS: { id: CatalogGroup | "all"; label: string }[] = [
  { id: "all", label: "All" },
  { id: "lab", label: "Model makers" },
  { id: "inference", label: "Fast inference" },
  { id: "aggregator", label: "Routers" },
  { id: "cloud", label: "Clouds" },
  { id: "local", label: "On your machine" },
];

export function host(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

export function filterCatalog(rows: CatalogProvider[], q: string, group: CatalogGroup | "all"): CatalogProvider[] {
  const needle = q.trim().toLowerCase();
  return rows.filter(
    (p) =>
      (group === "all" || p.group === group) &&
      (!needle || p.name.toLowerCase().includes(needle) || p.slug.toLowerCase().includes(needle) || p.base_url.toLowerCase().includes(needle)),
  );
}

export function ProviderCatalogPicker({ onPick, onCustom }: { onPick: (p: CatalogProvider) => void; onCustom: () => void }) {
  const catalog = useProviderCatalog();
  const [q, setQ] = useState("");
  const [group, setGroup] = useState<CatalogGroup | "all">("all");
  const rows = useMemo(() => filterCatalog(catalog.data?.providers ?? [], q, group), [catalog.data, q, group]);

  return (
    <div className="grid gap-3">
      <div className="relative">
        <Search className="pointer-events-none absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
        <Input autoFocus value={q} onChange={(e) => setQ(e.target.value)} placeholder={catalog.data ? `Search ${catalog.data.providers.length} provider${catalog.data.providers.length === 1 ? "" : "s"}…` : "Search providers…"} aria-label="Search providers" className="pl-8" />
      </div>
      <div role="tablist" aria-label="Kind of provider" className="flex flex-wrap gap-1.5">
        {GROUPS.map((g) => (
          <button
            key={g.id}
            type="button"
            role="tab"
            aria-selected={group === g.id}
            onClick={() => setGroup(g.id)}
            className={cn("rounded-full px-2.5 py-1 text-xs transition-colors", group === g.id ? "bg-foreground text-background" : "bg-muted text-muted-foreground hover:text-foreground")}
          >
            {g.label}
          </button>
        ))}
      </div>
      {catalog.error ? (
        <p role="alert" className="text-sm text-destructive">{(catalog.error as Error).message}</p>
      ) : (
        <div className="grid max-h-[50vh] grid-cols-1 gap-2 overflow-y-auto pr-1 sm:grid-cols-2">
          {catalog.isLoading && <p className="text-sm text-muted-foreground">Loading…</p>}
          {rows.map((p) => (
            <button
              key={p.slug}
              type="button"
              disabled={p.added}
              onClick={() => onPick(p)}
              className="flex items-start justify-between gap-2 rounded-lg border border-border px-3 py-2.5 text-left transition-colors hover:bg-muted/50 disabled:cursor-default disabled:opacity-60 disabled:hover:bg-transparent"
            >
              <span className="min-w-0">
                <span className="block truncate text-sm font-medium">{p.name}</span>
                <span className="block truncate text-xs text-muted-foreground">{host(p.base_url)}</span>
                {p.proven ? (
                  <span className="mt-1 flex flex-wrap gap-1" title={`Proven through the gateway on ${p.proven.date} with ${p.proven.model}`}>
                    {(p.proven.features ?? []).map((f) => (
                      <span key={f} className="rounded bg-muted px-1.5 py-0.5 text-[11px] text-muted-foreground">{FEATURE_LABELS[f] ?? f}</span>
                    ))}
                  </span>
                ) : (
                  <span className="mt-1 flex" title="Set up from its documentation; no call has gone through the gateway yet">
                    <span className="rounded border border-dashed border-border px-1.5 py-0.5 text-[11px] text-muted-foreground">Not tested yet</span>
                  </span>
                )}
              </span>
              {p.added && <span className="flex shrink-0 items-center gap-1 text-xs text-muted-foreground"><Check className="h-3 w-3" />Added</span>}
            </button>
          ))}
          {!catalog.isLoading && !rows.length && <p className="text-sm text-muted-foreground">No provider matches. Add it yourself below.</p>}
        </div>
      )}
      <p className="text-xs text-muted-foreground">Each tag was checked by a real call through the gateway. A provider marked Not tested yet is set up from its own documentation: test it with your key in Settings → Diagnostics. Any other OpenAI-compatible provider can be set up by hand.</p>
      <button type="button" onClick={onCustom} className="flex items-center gap-1.5 justify-self-start text-sm text-muted-foreground hover:text-foreground">
        <Plus className="h-4 w-4" />
        Another provider, set up by hand
      </button>
    </div>
  );
}
