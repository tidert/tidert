import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import {
  AppWindow,
  Code2,
  Layers3,
  MessagesSquare,
  Table2,
  Timer,
  UsersRound,
} from "lucide-react";
import { CopyBlock, GetStarted } from "@/components/admin/GetStarted";
import { Paged } from "@/components/admin/Paged";
import { PageContainer, SectionHeader, StatCard } from "@/components/admin/Primitives";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { TableScroll } from "@/components/ui/table-scroll";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { getApiBaseUrl } from "@/lib/api/client";
import { useUsageByApp, type UsageAppRow } from "@/lib/api/usage";
import { count, usd } from "@/lib/spend";

type SortKey =
  | "tokens_total"
  | "cost_usd"
  | "requests"
  | "users"
  | "agents"
  | "sessions"
  | "last_seen_at";
type SortDir = "asc" | "desc";

export function buildAppTagSnippets(baseUrl: string, appName: string) {
  const v1 = `${(baseUrl || "http://localhost:8002").replace(/\/+$/, "")}/v1`;
  const quotedApp = JSON.stringify(appName);
  const quotedHeader = JSON.stringify(`X-App-Id: ${appName}`);
  return {
    curl: `curl ${v1}/chat/completions \\
  -H "Authorization: Bearer $TIDE_API_KEY" \\
  -H "Content-Type: application/json" \\
  -H ${quotedHeader} \\
  -d '{
    "model": "gpt-4o-mini",
    "messages": [{"role": "user", "content": "Hello"}]
  }'`,
    ts: `import OpenAI from "openai";

const client = new OpenAI({
  baseURL: "${v1}",
  apiKey: process.env.TIDE_API_KEY,
  defaultHeaders: {
    "X-App-Id": ${quotedApp},
  },
});

const completion = await client.chat.completions.create({
  model: "gpt-4o-mini",
  messages: [{ role: "user", content: "Hello" }],
});`,
    py: `import os
from openai import OpenAI

client = OpenAI(
    base_url="${v1}",
    api_key=os.environ["TIDE_API_KEY"],
    default_headers={
        "X-App-Id": ${quotedApp},
    },
)

completion = client.chat.completions.create(
    model="gpt-4o-mini",
    messages=[{"role": "user", "content": "Hello"}],
)`,
  };
}

export function AppTagDialog({
  appName,
  triggerLabel,
}: {
  appName: string;
  triggerLabel: string;
}) {
  const snippets = useMemo(
    () => buildAppTagSnippets(getApiBaseUrl(), appName),
    [appName],
  );

  return (
    <Dialog>
      <DialogTrigger asChild>
        <Button variant="outline" size="sm" className="h-8 gap-1.5 text-xs">
          <Code2 className="h-3.5 w-3.5" />
          <span>{triggerLabel}</span>
        </Button>
      </DialogTrigger>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>Tag requests by application</DialogTitle>
          <DialogDescription>
            The TideRT runtime sends <code className="font-mono text-xs">X-Runtime-App-Id</code> automatically. Any external SDK or HTTP client can pass <code className="font-mono text-xs">X-App-Id</code> or <code className="font-mono text-xs">X-Title</code> to isolate spend, models, latency, and logs per product.
          </DialogDescription>
        </DialogHeader>
        <Tabs defaultValue="ts" className="w-full">
          <TabsList className="grid w-full grid-cols-3">
            <TabsTrigger value="ts">TypeScript</TabsTrigger>
            <TabsTrigger value="py">Python</TabsTrigger>
            <TabsTrigger value="curl">cURL</TabsTrigger>
          </TabsList>
          <TabsContent value="ts">
            <CopyBlock code={snippets.ts} />
          </TabsContent>
          <TabsContent value="py">
            <CopyBlock code={snippets.py} />
          </TabsContent>
          <TabsContent value="curl">
            <CopyBlock code={snippets.curl} />
          </TabsContent>
        </Tabs>
      </DialogContent>
    </Dialog>
  );
}

/**
 * Top-level applications index. Lists every app seen in the selected
 * window with headline KPIs, spend share, average cost per call, and drilldowns.
 */
export default function AppsList() {
  const [days, setDays] = useState<number>(30);
  const [sortKey, setSortKey] = useState<SortKey>("cost_usd");
  const [sortDir, setSortDir] = useState<SortDir>("desc");
  const q = useUsageByApp(days, 200);

  const apps = useMemo(() => {
    const all = q.data?.apps ?? [];
    return [...all].sort((a, b) => {
      const av = a[sortKey as keyof UsageAppRow];
      const bv = b[sortKey as keyof UsageAppRow];
      if (av == null && bv == null) return 0;
      if (av == null) return 1;
      if (bv == null) return -1;
      const cmp = av < bv ? -1 : av > bv ? 1 : 0;
      return sortDir === "desc" ? -cmp : cmp;
    });
  }, [q.data, sortKey, sortDir]);

  const totals = useMemo(() => {
    let cost = 0;
    let requests = 0;
    let tokens = 0;
    let tokensIn = 0;
    let tokensOut = 0;
    for (const a of apps) {
      cost += a.cost_usd;
      requests += a.requests;
      tokens += a.tokens_total;
      tokensIn += a.tokens_input;
      tokensOut += a.tokens_output;
    }
    return { cost, requests, tokens, tokensIn, tokensOut };
  }, [apps]);

  const toggleSort = (key: SortKey) => {
    if (sortKey === key) setSortDir(sortDir === "desc" ? "asc" : "desc");
    else {
      setSortKey(key);
      setSortDir("desc");
    }
  };

  return (
    <PageContainer>
      <SectionHeader
        docs="monitor#apps"
        title="Apps"
        description="Spend, throughput, users, and latency isolated per application."
        action={
          <div className="flex items-center gap-2">
            <AppTagDialog appName="support-assistant" triggerLabel="Tag an app" />
            <Select value={String(days)} onValueChange={(v) => setDays(Number(v))}>
              <SelectTrigger className="h-8 w-32 text-xs">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="1">1 day</SelectItem>
                <SelectItem value="7">7 days</SelectItem>
                <SelectItem value="30">30 days</SelectItem>
                <SelectItem value="90">90 days</SelectItem>
              </SelectContent>
            </Select>
          </div>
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
          description="Calls are grouped by app with X-Runtime-App-Id, X-App-Id, or X-Title. The TideRT runtime sends X-Runtime-App-Id for you; any other client can add X-App-Id or X-Title."
          docs="monitor#apps"
          features={[
            {
              icon: AppWindow,
              title: "One cockpit per app",
              text: "Daily spend curve, model mix, requests, tokens, users, and agents.",
            },
            {
              icon: Timer,
              title: "Latency and throughput",
              text: "Average response time and tokens/sec across each application's calls.",
            },
            {
              icon: UsersRound,
              title: "Who uses it",
              text: "Open an app to see its users, agents, and recent request stream.",
            },
            {
              icon: MessagesSquare,
              title: "Conversation depth",
              text: "Turns per session whenever an app groups multi-turn conversations.",
            },
          ]}
        >
          <CopyBlock code={'-H "X-App-Id: support-assistant"'} />
        </GetStarted>
      ) : (
        <>
          <div className="mb-4 grid grid-cols-2 gap-3 lg:grid-cols-4">
            <StatCard
              compact
              label="Active apps"
              value={apps.length}
              hint={`Last ${days} day${days !== 1 ? "s" : ""}`}
            />
            <StatCard
              compact
              label="Attributed spend"
              value={usd(totals.cost)}
              hint={
                totals.requests > 0
                  ? `${usd(totals.cost / totals.requests)} / call`
                  : undefined
              }
              accent="primary"
            />
            <StatCard
              compact
              label="Requests"
              value={totals.requests.toLocaleString()}
              hint="Tagged via X-Runtime-App-Id, X-App-Id, or X-Title"
            />
            <StatCard
              compact
              label="Tokens"
              value={count(totals.tokens)}
              hint={`${count(totals.tokensIn)} in / ${count(totals.tokensOut)} out`}
            />
          </div>

          <section className="surface overflow-hidden rounded-xl border border-border/60 bg-card p-4">
            <Paged rows={apps}>
              {(pageRows) => (
                <TableScroll surface={false} maxHeight="68vh">
                  <table className="w-full min-w-[880px] text-sm">
                    <thead className="sticky top-0 z-10 bg-card">
                      <tr className="border-b border-border/40 text-left text-xs font-medium text-muted-foreground">
                        <th className="min-w-[210px] px-3 pb-2.5 font-medium">Application</th>
                        <SortHead label="Spend" k="cost_usd" cur={sortKey} dir={sortDir} onClick={toggleSort} />
                        <SortHead label="Requests" k="requests" cur={sortKey} dir={sortDir} onClick={toggleSort} />
                        <SortHead label="Tokens (in / out)" k="tokens_total" cur={sortKey} dir={sortDir} onClick={toggleSort} />
                        <th className="px-3 pb-2.5 text-right font-medium">Cost / call</th>
                        <SortHead label="Users" k="users" cur={sortKey} dir={sortDir} onClick={toggleSort} />
                        <SortHead label="Agents" k="agents" cur={sortKey} dir={sortDir} onClick={toggleSort} />
                        <SortHead label="Sessions" k="sessions" cur={sortKey} dir={sortDir} onClick={toggleSort} />
                        <th className="px-3 pb-2.5 text-right font-medium" title="Average upstream latency">
                          Avg latency
                        </th>
                        <SortHead label="Last call" k="last_seen_at" cur={sortKey} dir={sortDir} onClick={toggleSort} />
                        <th className="px-3 pb-2.5 text-right font-medium">Pivot</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-border/20 text-[13px]">
                      {pageRows.map((a) => {
                        const sharePct =
                          totals.cost > 0 ? Math.min(100, (a.cost_usd / totals.cost) * 100) : 0;
                        const avgCost = a.requests > 0 ? a.cost_usd / a.requests : 0;
                        return (
                          <tr key={a.app_id} className="transition-colors hover:bg-muted/25">
                            <td className="px-3 py-3">
                              <Link
                                to={`/apps/${encodeURIComponent(a.app_id)}`}
                                className="group inline-flex items-center gap-2 font-medium text-foreground hover:text-primary"
                              >
                                <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border border-border/70 bg-muted/40 text-muted-foreground transition-colors group-hover:border-primary/40 group-hover:text-primary">
                                  <Layers3 className="h-3.5 w-3.5" />
                                </span>
                                <span className="truncate font-mono text-xs">{a.app_id}</span>
                              </Link>
                            </td>

                            <td className="px-3 py-3 text-right font-mono text-xs tabular-nums">
                              <div className="font-semibold text-foreground">{usd(a.cost_usd)}</div>
                              <div className="mt-1 flex items-center justify-end gap-1.5">
                                <div className="h-1 w-14 overflow-hidden rounded-full bg-muted">
                                  <div
                                    className="h-full rounded-full bg-primary"
                                    style={{ width: `${sharePct}%` }}
                                  />
                                </div>
                                <span className="text-[10.5px] text-muted-foreground">
                                  {sharePct.toFixed(0)}%
                                </span>
                              </div>
                            </td>

                            <td className="px-3 py-3 text-right font-mono text-xs tabular-nums text-foreground">
                              {a.requests.toLocaleString()}
                            </td>

                            <td className="px-3 py-3 text-right font-mono text-xs tabular-nums">
                              <div className="text-foreground">{count(a.tokens_total)}</div>
                              <div className="text-[11px] text-muted-foreground">
                                {count(a.tokens_input)} / {count(a.tokens_output)}
                              </div>
                            </td>

                            <td className="px-3 py-3 text-right font-mono text-xs tabular-nums text-muted-foreground">
                              {usd(avgCost)}
                            </td>

                            <td className="px-3 py-3 text-right font-mono text-xs tabular-nums text-foreground">
                              {a.users.toLocaleString()}
                            </td>

                            <td className="px-3 py-3 text-right font-mono text-xs tabular-nums text-muted-foreground">
                              {a.agents > 0 ? a.agents.toLocaleString() : "-"}
                            </td>

                            <td className="px-3 py-3 text-right font-mono text-xs tabular-nums text-muted-foreground">
                              {a.sessions > 0 ? a.sessions.toLocaleString() : "-"}
                            </td>

                            <td className="px-3 py-3 text-right font-mono text-xs tabular-nums text-muted-foreground">
                              {formatLatency(a.avg_latency_ms)}
                            </td>

                            <td className="whitespace-nowrap px-3 py-3 text-right font-mono text-xs tabular-nums text-muted-foreground">
                              {a.last_seen_at ? formatShortDate(a.last_seen_at) : "-"}
                            </td>

                            <td className="px-3 py-3 text-right">
                              <Link
                                to={`/usage?tab=pivot&app=${encodeURIComponent(a.app_id)}`}
                                className="inline-flex items-center gap-1 rounded-md border border-border/60 px-2 py-1 text-xs font-medium text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
                              >
                                <Table2 className="h-3 w-3" />
                                <span>Pivot</span>
                              </Link>
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </TableScroll>
              )}
            </Paged>
          </section>
        </>
      )}
    </PageContainer>
  );
}

function formatLatency(ms: number | null | undefined): string {
  if (ms == null || ms <= 0) return "-";
  if (ms < 1000) return `${Math.round(ms)} ms`;
  return `${(ms / 1000).toFixed(2)} s`;
}

function formatShortDate(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString("en-US", {
    month: "short",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
}

function SortHead({
  label,
  k,
  cur,
  dir,
  onClick,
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
      className={`cursor-pointer select-none whitespace-nowrap px-3 pb-2.5 text-right font-medium hover:text-foreground ${
        active ? "text-foreground" : ""
      }`}
      onClick={() => onClick(k)}
    >
      {label}
      <span className="ml-1 text-[10px] opacity-60">
        {active ? (dir === "desc" ? "▼" : "▲") : "↕"}
      </span>
    </th>
  );
}
