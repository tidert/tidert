import { useMemo, useState } from "react";
import { AppWindow, MessagesSquare, Timer, UsersRound } from "lucide-react";
import { GetStarted, CopyBlock } from "@/components/admin/GetStarted";
import { Link } from "react-router-dom";
import { Layers3 } from "lucide-react";
import { PageContainer, SectionHeader } from "@/components/admin/Primitives";
import { TableScroll } from "@/components/ui/table-scroll";
import {
  Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from "@/components/ui/select";
import { useUsageByApp } from "@/lib/api/usage";
import { Paged } from "@/components/admin/Paged";

type SortKey = "tokens_total" | "cost_usd" | "requests" | "users" | "agents" | "sessions" | "last_seen_at";
type SortDir = "asc" | "desc";

/**
 * Top-level apps index. Lists every app the cluster has seen in the
 * last N days, sorted by tokens. Click an app -> AppDetail.
 */
export default function AppsList() {
  const [days, setDays] = useState<number>(30);
  const [sortKey, setSortKey] = useState<SortKey>("tokens_total");
  const [sortDir, setSortDir] = useState<SortDir>("desc");
  const q = useUsageByApp(days, 200);

  const apps = useMemo(() => {
    const all = q.data?.apps ?? [];
    const sorted = [...all].sort((a, b) => {
      const av = (a as any)[sortKey];
      const bv = (b as any)[sortKey];
      if (av == null && bv == null) return 0;
      if (av == null) return 1;
      if (bv == null) return -1;
      const cmp = av < bv ? -1 : av > bv ? 1 : 0;
      return sortDir === "desc" ? -cmp : cmp;
    });
    return sorted;
  }, [q.data, sortKey, sortDir]);

  const toggleSort = (key: SortKey) => {
    if (sortKey === key) setSortDir(sortDir === "desc" ? "asc" : "desc");
    else { setSortKey(key); setSortDir("desc"); }
  };

  return (
    <PageContainer>
      <SectionHeader
        docs="monitor#apps"
        title="Apps"
        description="Apps by tokens."
        action={
          <Select value={String(days)} onValueChange={(v) => setDays(Number(v))}>
            <SelectTrigger className="h-[34px] w-32 font-mono text-xs">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="1">1 day</SelectItem>
              <SelectItem value="7">7 days</SelectItem>
              <SelectItem value="30">30 days</SelectItem>
              <SelectItem value="90">90 days</SelectItem>
            </SelectContent>
          </Select>
        }
      />


      {q.isLoading ? (
        <div className="mt-4 space-y-2">
          {Array.from({ length: 5 }).map((_, i) => (
            <div key={i} className="h-10 animate-pulse rounded-md bg-muted/40" />
          ))}
        </div>
      ) : apps.length === 0 ? (
          <GetStarted
            icon={AppWindow}
            title={`No app in the last ${days} day${days !== 1 ? "s" : ""}`}
            description="Calls are grouped by app with the X-Runtime-App-Id header. The TideRT runtime sends it for you; any other client can add it."
            docs="monitor#apps"
            features={[
              { icon: AppWindow, title: "One row per app", text: "Its requests, tokens, cost, users, agents and sessions." },
              { icon: Timer, title: "How fast it is served", text: "The average latency of its calls." },
              { icon: UsersRound, title: "Who uses it", text: "Open an app to see its own users and agents." },
              { icon: MessagesSquare, title: "How deep conversations go", text: "Turns per conversation, app by app." },
            ]}
          >
            <CopyBlock code={'-H "X-Runtime-App-Id: support-assistant"'} />
          </GetStarted>
      ) : (
        <TableScroll
          maxHeight="70vh"
          surface={false}
          className="mt-4 rounded-xl border border-border/40 bg-card/30"
        >
          <Paged rows={apps}>{(pageRows) => (
          <table className="w-full text-base">
            <thead className="sticky top-0 z-10 bg-card/95 backdrop-blur">
              <tr className="border-b border-border/30 text-left text-xs font-medium text-foreground">
                <th className="px-4 py-3 font-normal min-w-[200px]">app</th>
                <SortHead label="requests" k="requests" cur={sortKey} dir={sortDir} onClick={toggleSort} />
                <SortHead label="tokens" k="tokens_total" cur={sortKey} dir={sortDir} onClick={toggleSort} />
                <SortHead label="cost" k="cost_usd" cur={sortKey} dir={sortDir} onClick={toggleSort} />
                <SortHead label="users" k="users" cur={sortKey} dir={sortDir} onClick={toggleSort} />
                <SortHead label="agents" k="agents" cur={sortKey} dir={sortDir} onClick={toggleSort} />
                <SortHead label="sessions" k="sessions" cur={sortKey} dir={sortDir} onClick={toggleSort} />
                <th
                  className="px-4 py-3 text-right font-normal min-w-[90px]"
                  title="Average upstream latency in milliseconds"
                >
                  avg ms
                </th>
                <SortHead label="last seen" k="last_seen_at" cur={sortKey} dir={sortDir} onClick={toggleSort} />
              </tr>
            </thead>
            <tbody className="font-mono text-sm">
              {pageRows.map((a) => (
                <tr key={a.app_id} className="border-b border-border/10 hover:bg-muted/20">
                  <td className="px-4 py-2.5">
                    <Link
                      to={`/apps/${encodeURIComponent(a.app_id)}`}
                      className="inline-flex items-center gap-1.5 text-primary hover:underline"
                    >
                      <Layers3 className="h-4 w-4" />
                      {a.app_id}
                    </Link>
                  </td>
                  <td className="px-4 py-2.5 text-right">{a.requests.toLocaleString()}</td>
                  <td className="px-4 py-2.5 text-right">{fmtBigInt(a.tokens_total)}</td>
                  <td className="px-4 py-2.5 text-right">${a.cost_usd.toFixed(6)}</td>
                  <td className="px-4 py-2.5 text-right">{a.users}</td>
                  <td className="px-4 py-2.5 text-right">{a.agents}</td>
                  <td className="px-4 py-2.5 text-right">{a.sessions}</td>
                  <td className="px-4 py-2.5 text-right text-muted-foreground">{a.avg_latency_ms ?? "-"}</td>
                  <td className="px-4 py-2.5 text-right text-muted-foreground">
                    {a.last_seen_at ? new Date(a.last_seen_at).toLocaleString() : "-"}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          )}</Paged>
        </TableScroll>
      )}
    </PageContainer>
  );
}

function fmtBigInt(n: number): string {
  if (n >= 1e9) return `${(n / 1e9).toFixed(1)}B`;
  if (n >= 1e6) return `${(n / 1e6).toFixed(1)}M`;
  if (n >= 1e3) return `${(n / 1e3).toFixed(1)}k`;
  return String(Math.round(n));
}

function SortHead({
  label, k, cur, dir, onClick,
}: {
  label: string;
  k: SortKey;
  cur: SortKey;
  dir: SortDir;
  onClick: (k: SortKey) => void;
}) {
  const active = cur === k;
  return (
    <th
      className={`cursor-pointer select-none px-4 py-3 text-right font-normal hover:text-foreground ${
        active ? "text-foreground" : ""
      }`}
      onClick={() => onClick(k)}
    >
      {label}
      <span className="ml-1 text-xs opacity-60">
        {active ? (dir === "desc" ? "▼" : "▲") : "↕"}
      </span>
    </th>
  );
}
