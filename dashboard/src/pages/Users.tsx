import { useMemo, useState } from "react";
import { useNavigate } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { ArrowRight, ArrowRightLeft, ChevronLeft, ChevronRight, Gauge, Search, TrendingUp, Users as UsersIcon, X } from "lucide-react";
import { GetStarted, PrimaryLink } from "@/components/admin/GetStarted";
import { PageContainer, SectionHeader } from "@/components/admin/Primitives";
import { ExportButton } from "@/components/admin/ExportButton";
import { UserAvatar } from "@/components/admin/UserAvatar";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Checkbox } from "@/components/ui/checkbox";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { toast } from "@/components/ui/use-toast";
import { useAdminUsers } from "@/lib/api/auth";
import { usePlans } from "@/lib/api/plans";
import { useUsageTopUsers } from "@/lib/api/usage";
import { api, GatewayApiError } from "@/lib/api/client";
import { ago, useNow } from "@/lib/now";
import { usd } from "@/lib/spend";
import { cn } from "@/lib/utils";

const PAGE_SIZE = 25;
const SPEND_RANK = 100;

function shortDate(iso: string): string {
  return new Date(iso).toLocaleDateString("en-US", { month: "short", day: "numeric", year: "numeric" });
}

export default function Users() {
  const nav = useNavigate();
  const qc = useQueryClient();
  const now = useNow(30_000);
  const [draft, setDraft] = useState("");
  const [q, setQ] = useState("");
  const [page, setPage] = useState(0);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [planForSelected, setPlanForSelected] = useState("");
  const [busy, setBusy] = useState(false);
  const list = useAdminUsers({ q, limit: PAGE_SIZE, offset: page * PAGE_SIZE });
  const plans = usePlans();
  const spend = useUsageTopUsers("cost_usd", 30, SPEND_RANK);
  const users = list.data?.users ?? [];

  const planName = useMemo(() => new Map((plans.data ?? []).map((p) => [p.id, p.name])), [plans.data]);
  const defaultPlan = useMemo(() => (plans.data ?? []).find((p) => p.is_default), [plans.data]);
  const spendOf = useMemo(() => new Map((spend.data?.users ?? []).map((u) => [u.user_id, u.value])), [spend.data]);
  const rankFull = (spend.data?.users.length ?? 0) >= SPEND_RANK;
  const floor = spend.data?.users[spend.data.users.length - 1]?.value ?? 0;
  const topSpend = spend.data?.users[0]?.value ?? 0;

  const toggle = (id: string) =>
    setSelected((s) => {
      const n = new Set(s);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });
  const allOnPage = users.length > 0 && users.every((u) => selected.has(u.id));
  const togglePage = () =>
    setSelected((s) => {
      const n = new Set(s);
      for (const u of users) {
        if (allOnPage) n.delete(u.id);
        else n.add(u.id);
      }
      return n;
    });

  const assignPlan = async () => {
    if (!planForSelected || selected.size === 0) return;
    setBusy(true);
    let failed = 0;
    for (const id of selected) {
      try {
        await api(`/admin/quota/users/${encodeURIComponent(id)}`, { method: "PUT", body: { plan_id: planForSelected } });
      } catch {
        failed++;
      }
    }
    setBusy(false);
    qc.invalidateQueries({ queryKey: ["users"] });
    toast({
      title: failed ? `Plan set for ${selected.size - failed} of ${selected.size} users` : `Plan set for ${selected.size} users`,
      variant: failed ? "destructive" : undefined,
    });
    if (!failed) setSelected(new Set());
  };

  const search = (value: string) => {
    setPage(0);
    setQ(value.trim());
  };
  const typed = draft.trim();

  return (
    <PageContainer>
      <SectionHeader
        docs="monitor#users"
        title="Users"
        description="Everyone the gateway served."
        action={
          <ExportButton
            rows={users}
            filename="users"
            columns={[
              { key: "id", label: "user_id" },
              { key: "email", label: "email" },
              { key: "display_name", label: "name" },
              { key: "plan_id", label: "plan" },
              { key: "wallet_usd", label: "wallet_usd" },
              { key: "first_seen_at", label: "first_seen_at" },
              { key: "last_seen_at", label: "last_seen_at" },
            ]}
          />
        }
      />

      <form
        className="mb-4 flex items-center gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          search(draft);
        }}
      >
        <div className="relative max-w-md flex-1">
          <Search className="pointer-events-none absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
          <Input className="h-9 pl-8 pr-8" value={draft} onChange={(e) => setDraft(e.target.value)} placeholder="Search by name, email or id" aria-label="Search users" />
          {draft && (
            <button
              type="button"
              aria-label="Clear search"
              onClick={() => {
                setDraft("");
                search("");
              }}
              className="absolute right-2 top-1/2 -translate-y-1/2 rounded p-0.5 text-muted-foreground hover:text-foreground"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          )}
        </div>
        <Button type="submit" variant="outline" size="sm" className="h-9">Search</Button>
        {list.data && <span className="ml-auto text-xs text-muted-foreground tabular-nums">{list.data.total.toLocaleString()} {list.data.total === 1 ? "user" : "users"}</span>}
      </form>

      {selected.size > 0 && (
        <div className="mb-3 flex flex-wrap items-center gap-2 rounded-xl border border-primary/25 bg-primary/[0.06] px-3 py-2 text-sm">
          <span className="font-medium tabular-nums">{selected.size} selected</span>
          <span className="text-muted-foreground">·</span>
          <span className="text-muted-foreground">Move to</span>
          <Select value={planForSelected} onValueChange={setPlanForSelected}>
            <SelectTrigger className="h-8 w-44"><SelectValue placeholder="Choose a plan" /></SelectTrigger>
            <SelectContent>
              {(plans.data ?? []).map((p) => (
                <SelectItem key={p.id} value={p.id}>{p.name}</SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Button size="sm" className="h-8" disabled={!planForSelected || busy} onClick={assignPlan}>{busy ? "Applying…" : "Apply"}</Button>
          <Button size="sm" variant="ghost" className="ml-auto h-8" onClick={() => setSelected(new Set())}>Clear</Button>
        </div>
      )}

      <div className="surface overflow-hidden rounded-xl">
        <div className="overflow-x-auto">
          <table className="w-full min-w-[860px] text-sm">
            <thead>
              <tr className="border-b border-border text-left text-xs font-medium text-muted-foreground">
                <th className="w-10 py-2.5 pl-4">
                  <Checkbox checked={allOnPage} onCheckedChange={togglePage} aria-label="Select every user on this page" disabled={users.length === 0} />
                </th>
                <th className="py-2.5 pr-3 font-medium">User</th>
                <th className="px-3 py-2.5 font-medium">Plan</th>
                <th className="px-3 py-2.5 text-right font-medium">Spend · 30 days</th>
                <th className="px-3 py-2.5 text-right font-medium">Wallet</th>
                <th className="px-3 py-2.5 font-medium">Last active</th>
                <th className="px-3 py-2.5 font-medium">Since</th>
                <th className="w-8" />
              </tr>
            </thead>
            <tbody className="divide-y divide-border/60">
              {list.isLoading &&
                Array.from({ length: 6 }).map((_, i) => (
                  <tr key={i}>
                    <td colSpan={8} className="px-4 py-3">
                      <div className="h-7 animate-pulse rounded-md bg-muted/40" />
                    </td>
                  </tr>
                ))}
              {list.error && (
                <tr>
                  <td colSpan={8} className="py-10 text-center text-sm text-destructive">
                    {list.error instanceof GatewayApiError ? list.error.message : "The gateway did not answer."}
                  </td>
                </tr>
              )}
              {!list.isLoading && !list.error && users.length === 0 && (
                <tr>
                  <td colSpan={8} className={q ? "py-12 text-center text-sm text-muted-foreground" : "p-0"}>
                    {q ? (
                      <div className="space-y-2">
                        <div>No user matches “{q}”.</div>
                        <Button variant="outline" size="sm" className="h-8 gap-1.5" onClick={() => nav(`/users/${encodeURIComponent(q)}`)}>
                          Open {q} as a user id <ArrowRight className="h-3.5 w-3.5" />
                        </Button>
                        <p className="text-xs">A plan or a wallet can be set before the gateway sees them.</p>
                      </div>
                    ) : (
                      <GetStarted
                        icon={UsersIcon}
                        title="No user has called the gateway yet"
                        description="The gateway always knows who called: the owner of the API key, or the user named in the runtime's token. When one key serves many people, X-Runtime-End-User names the person behind each call."
                        docs="monitor#users"
                        className="whitespace-normal"
                        action={<PrimaryLink to="/api-keys">Create an API key</PrimaryLink>}
                        features={[
                          { icon: UsersIcon, title: "Everyone who called", text: "With their plan, their wallet, and when they were first and last seen." },
                          { icon: Gauge, title: "Their quota counters", text: "For every window, with a reset when you need one." },
                          { icon: ArrowRightLeft, title: "Another plan in one click", text: "Move a user to another plan from their page." },
                          { icon: TrendingUp, title: "Where their spend is heading", text: "Projected for the rest of the month." },
                        ]}
                      />
                    )}
                  </td>
                </tr>
              )}
              {users.map((u) => {
                const spent = spendOf.get(u.id);
                const spendLabel = !spend.data ? "" : spent !== undefined ? usd(spent) : rankFull ? `< ${usd(floor)}` : usd(0);
                const share = spent !== undefined && topSpend > 0 ? (spent / topSpend) * 100 : 0;
                const isSelected = selected.has(u.id);
                return (
                  <tr
                    key={u.id}
                    className={cn("group cursor-pointer transition-colors hover:bg-muted/30", isSelected && "bg-primary/[0.04]")}
                    onClick={() => nav(`/users/${encodeURIComponent(u.id)}`)}
                  >
                    <td className="py-2.5 pl-4" onClick={(e) => e.stopPropagation()}>
                      <Checkbox checked={isSelected} onCheckedChange={() => toggle(u.id)} aria-label={`Select ${u.display_name || u.email || u.id}`} />
                    </td>
                    <td className="py-2.5 pr-3">
                      <div className="flex min-w-0 items-center gap-3">
                        <UserAvatar name={u.display_name} email={u.email} id={u.id} />
                        <div className="min-w-0">
                          <div className="truncate font-medium text-foreground">{u.display_name || u.email || u.id}</div>
                          <div className="truncate text-xs text-muted-foreground" title={u.id}>{u.display_name && u.email ? u.email : u.id}</div>
                        </div>
                      </div>
                    </td>
                    <td className="px-3 py-2.5">
                      <PlanPill name={u.plan_id ? planName.get(u.plan_id) ?? u.plan_id : defaultPlan?.name} isDefault={!u.plan_id} />
                    </td>
                    <td className="px-3 py-2.5 text-right">
                      <div className="font-medium tabular-nums text-foreground">{spendLabel}</div>
                      <div className="ml-auto mt-1 h-1 w-20 overflow-hidden rounded-full bg-muted">
                        <div className="h-full rounded-full bg-primary/70" style={{ width: `${share}%` }} />
                      </div>
                    </td>
                    <td className="px-3 py-2.5 text-right tabular-nums">
                      {u.wallet_usd > 0 ? <span className="text-foreground">{usd(u.wallet_usd)}</span> : <span className="text-muted-foreground">—</span>}
                    </td>
                    <td className="px-3 py-2.5 text-muted-foreground" title={new Date(u.last_seen_at).toLocaleString()}>
                      <span className="inline-flex items-center gap-1.5">
                        <span className={cn("h-1.5 w-1.5 rounded-full", now - new Date(u.last_seen_at).getTime() < 3_600_000 ? "bg-success" : "bg-muted-foreground/40")} />
                        {ago(now, u.last_seen_at)}
                      </span>
                    </td>
                    <td className="px-3 py-2.5 text-muted-foreground" title={new Date(u.first_seen_at).toLocaleString()}>{shortDate(u.first_seen_at)}</td>
                    <td className="pr-3 text-muted-foreground/0 transition-colors group-hover:text-muted-foreground">
                      <ChevronRight className="h-4 w-4" />
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </div>

      {(page > 0 || list.data?.has_more) && (
        <div className="mt-3 flex items-center justify-end gap-1 text-xs text-muted-foreground">
          <Button variant="ghost" size="sm" disabled={page === 0} onClick={() => setPage((p) => p - 1)} aria-label="Previous page"><ChevronLeft className="h-4 w-4" /></Button>
          <span className="tabular-nums">Page {page + 1} of {Math.max(1, Math.ceil((list.data?.total ?? 0) / PAGE_SIZE))}</span>
          <Button variant="ghost" size="sm" disabled={!list.data?.has_more} onClick={() => setPage((p) => p + 1)} aria-label="Next page"><ChevronRight className="h-4 w-4" /></Button>
        </div>
      )}
    </PageContainer>
  );
}

function PlanPill({ name, isDefault }: { name: string | undefined; isDefault: boolean }) {
  if (!name) return <span className="text-muted-foreground">—</span>;
  return (
    <span className="inline-flex items-center gap-1.5">
      <span className={cn("rounded-md px-2 py-0.5 text-xs font-medium", isDefault ? "bg-muted/60 text-muted-foreground" : "bg-secondary text-foreground ring-1 ring-inset ring-border")}>{name}</span>
      {isDefault && <span className="text-[11px] text-muted-foreground/70">default</span>}
    </span>
  );
}
