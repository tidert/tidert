import { useEffect, useMemo, useState, useSyncExternalStore, type ComponentType } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { Command } from "cmdk";
import { useNavigate } from "react-router-dom";
import { ArrowRight, BookOpen, Boxes, CornerDownLeft, GanttChart, Layers3, Moon, Search, Sun, User } from "lucide-react";
import { groups } from "@/components/admin/AppSidebar";
import { docsLink } from "@/components/admin/GetStarted";
import { Kbd, modKey } from "@/components/ui/kbd";
import { useUserDirectory } from "@/lib/api/auth";
import { useModels } from "@/lib/api/config";
import { useUsageByApp } from "@/lib/api/usage";
import { setTheme, storedTheme, subscribeTheme } from "@/lib/theme";
import { cn } from "@/lib/utils";

const OPEN_EVENT = "tide:command-palette";

export function openCommandPalette() {
  window.dispatchEvent(new Event(OPEN_EVENT));
}

type Entry = { id: string; group: string; title: string; hint?: string; keywords?: string; icon: ComponentType<{ className?: string }>; run: () => void };

function score(q: string, e: Entry): number {
  if (e.group === "Trace") return 100;
  const title = e.title.toLowerCase();
  if (!q) return 1;
  if (title === q) return 100;
  if (title.startsWith(q)) return 80;
  if (title.split(/[\s/._-]+/).some((w) => w.startsWith(q))) return 60;
  if (title.includes(q)) return 40;
  const extra = `${e.hint ?? ""} ${e.keywords ?? ""}`.toLowerCase();
  if (extra.includes(q)) return 20;
  return 0;
}

const LIMIT: Record<string, number> = { Users: 6, Models: 6, Apps: 6 };

function Results({ query, close }: { query: string; close: () => void }) {
  const navigate = useNavigate();
  const users = useUserDirectory();
  const models = useModels();
  const apps = useUsageByApp(30, 200);
  const theme = useSyncExternalStore(subscribeTheme, storedTheme);
  const go = (to: string) => () => {
    close();
    navigate(to);
  };
  const q = query.trim().toLowerCase();

  const entries = useMemo<Entry[]>(() => {
    const out: Entry[] = [];
    if (/^[0-9a-f]{32}$/.test(q)) out.push({ id: `trace:${q}`, group: "Trace", title: `Open trace ${q.slice(0, 12)}…`, icon: GanttChart, run: go(`/traces/${q}`) });
    for (const g of groups) for (const it of g.items) out.push({ id: `page:${it.url}`, group: "Pages", title: it.title, hint: g.label, icon: it.icon, run: go(it.url) });
    out.push({ id: "page:tiers", group: "Pages", title: "Tiers", hint: "Credentials", keywords: "categories", icon: groups.flatMap((g) => g.items).find((i) => i.url === "/credentials")!.icon, run: go("/credentials?tab=tiers") });
    if (q) {
      for (const [id, u] of users.data ?? []) out.push({ id: `user:${id}`, group: "Users", title: u.email || u.display_name || id, hint: u.plan_id ?? undefined, keywords: `${id} ${u.display_name ?? ""}`, icon: User, run: go(`/users/${encodeURIComponent(id)}`) });
      for (const m of models.data?.rows ?? []) out.push({ id: `model:${m.alias}`, group: "Models", title: m.alias, hint: m.provider_slug, keywords: m.real_model_id, icon: Boxes, run: go(`/models?q=${encodeURIComponent(m.alias)}`) });
      for (const a of apps.data?.apps ?? []) out.push({ id: `app:${a.app_id}`, group: "Apps", title: a.app_id, icon: Layers3, run: go(`/apps/${encodeURIComponent(a.app_id)}`) });
    }
    const next = theme === "dark" ? "light" : "dark";
    out.push({ id: "action:theme", group: "Actions", title: next === "dark" ? "Switch to dark mode" : "Switch to light mode", keywords: "theme appearance", icon: next === "dark" ? Moon : Sun, run: () => { setTheme(next); close(); } });
    const docs = docsLink();
    if (docs) out.push({ id: "action:docs", group: "Actions", title: "Open the documentation", keywords: "help docs", icon: BookOpen, run: () => { close(); window.open(docs, "_blank", "noopener,noreferrer"); } });
    return out;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [q, users.data, models.data, apps.data, theme]);

  const grouped = useMemo(() => {
    const by = new Map<string, { e: Entry; s: number }[]>();
    for (const e of entries) {
      const s = score(q, e);
      if (s <= 0) continue;
      const list = by.get(e.group) ?? [];
      list.push({ e, s });
      by.set(e.group, list);
    }
    return ["Trace", "Pages", "Users", "Models", "Apps", "Actions"]
      .map((g) => {
        const list = (by.get(g) ?? []).sort((a, b) => b.s - a.s);
        return { group: g, items: list.slice(0, LIMIT[g] ?? 50).map((x) => x.e) };
      })
      .filter((g) => g.items.length);
  }, [entries, q]);

  if (!grouped.length) {
    return (
      <Command.Empty className="flex flex-col items-center gap-1 px-6 py-12 text-center">
        <Search className="mb-2 h-5 w-5 text-muted-foreground/60" />
        <span className="text-sm font-medium">Nothing matches “{query.trim()}”</span>
        <span className="text-[13px] text-muted-foreground">Try a page, a user's email, a model alias, an app, or paste a trace id.</span>
      </Command.Empty>
    );
  }

  return (
    <>
      {grouped.map((g) => (
        <Command.Group
          key={g.group}
          heading={g.group}
          className="px-2 pb-1 [&_[cmdk-group-heading]]:px-2.5 [&_[cmdk-group-heading]]:pb-1.5 [&_[cmdk-group-heading]]:pt-3 [&_[cmdk-group-heading]]:text-[11px] [&_[cmdk-group-heading]]:font-medium [&_[cmdk-group-heading]]:uppercase [&_[cmdk-group-heading]]:tracking-wider [&_[cmdk-group-heading]]:text-muted-foreground"
        >
          {g.items.map((e) => (
            <Command.Item
              key={e.id}
              value={e.id}
              onSelect={e.run}
              className="group/item relative flex h-9 cursor-pointer select-none items-center gap-3 rounded-md px-2.5 text-[13px] text-foreground outline-none transition-colors data-[selected=true]:bg-muted"
            >
              <span className="grid h-6 w-6 flex-none place-items-center rounded-md border border-border/80 bg-background text-muted-foreground group-data-[selected=true]/item:text-foreground">
                <e.icon className="h-3.5 w-3.5" />
              </span>
              <span className="min-w-0 truncate">{e.title}</span>
              {e.hint && <span className="min-w-0 flex-none truncate text-xs text-muted-foreground">{e.hint}</span>}
              <ArrowRight className="ml-auto h-3.5 w-3.5 flex-none text-muted-foreground opacity-0 transition-opacity group-data-[selected=true]/item:opacity-100" />
            </Command.Item>
          ))}
        </Command.Group>
      ))}
    </>
  );
}

/** Every page, user, model and app one search away: Ctrl K or ⌘ K from anywhere. */
export function CommandPalette() {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setOpen((o) => !o);
      }
    };
    const onOpen = () => setOpen(true);
    window.addEventListener("keydown", onKey);
    window.addEventListener(OPEN_EVENT, onOpen);
    return () => {
      window.removeEventListener("keydown", onKey);
      window.removeEventListener(OPEN_EVENT, onOpen);
    };
  }, []);

  useEffect(() => {
    if (!open) setQuery("");
  }, [open]);

  return (
    <Dialog.Root open={open} onOpenChange={setOpen}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 bg-black/25 backdrop-blur-[2px] data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0 dark:bg-black/50" />
        <Dialog.Content
          aria-describedby={undefined}
          className={cn(
            "fixed left-1/2 top-[14vh] z-50 w-[calc(100vw-24px)] max-w-[640px] -translate-x-1/2 overflow-hidden rounded-xl border border-border/80 bg-popover text-popover-foreground shadow-[0_24px_64px_-12px_rgb(0_0_0/0.28),0_0_0_1px_rgb(0_0_0/0.02)] outline-none",
            "data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0 data-[state=closed]:zoom-out-[0.98] data-[state=open]:zoom-in-[0.98] data-[state=open]:slide-in-from-top-2 duration-150",
          )}
        >
          <Dialog.Title className="sr-only">Search</Dialog.Title>
          <Command shouldFilter={false} loop label="Search">
            <div className="flex items-center gap-3 border-b border-border/70 px-4">
              <Search className="h-4 w-4 flex-none text-muted-foreground" />
              <Command.Input
                value={query}
                onValueChange={setQuery}
                placeholder="Search pages, users, models, apps, or paste a trace id…"
                className="h-14 w-full bg-transparent text-[15px] outline-none placeholder:text-muted-foreground/80"
              />
              <Kbd>Esc</Kbd>
            </div>
            <Command.List className="max-h-[min(420px,60vh)] overflow-y-auto overscroll-contain pb-2">
              {open && <Results query={query} close={() => setOpen(false)} />}
            </Command.List>
            <div className="flex items-center gap-4 border-t border-border/70 bg-muted/30 px-4 py-2 text-xs text-muted-foreground">
              <span className="flex items-center gap-1.5"><Kbd>↑</Kbd><Kbd>↓</Kbd> to move</span>
              <span className="flex items-center gap-1.5"><Kbd><CornerDownLeft className="h-3 w-3" /></Kbd> to open</span>
              <span className="ml-auto flex items-center gap-1.5"><Kbd>{modKey}</Kbd><Kbd>K</Kbd> anywhere</span>
            </div>
          </Command>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
