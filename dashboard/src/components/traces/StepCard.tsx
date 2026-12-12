import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { Bot, GitFork, Sparkles, Wrench, X } from "lucide-react";
import { cn } from "@/lib/utils";
import type { Step, Trace } from "@/lib/traces/tree";
import { dur, tok, usd } from "@/lib/traces/format";

type Props = { step: Step; trace: Trace; color: string; anchor: DOMRect; running: boolean; onClose: () => void };

function status(s: Step, running: boolean): [string, string] {
  if (running) return ["Running", "hsl(var(--muted-foreground))"];
  if (s.endedOnError) return ["Ended on an error", "hsl(var(--destructive))"];
  if (s.error) return ["Failed", "hsl(var(--destructive))"];
  if (s.retry) return ["Succeeded after a failure", "#b07cff"];
  return ["Done", "hsl(var(--primary))"];
}

export function StepCard({ step: s, trace, color, anchor, running, onClose }: Props) {
  const ref = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState({ left: anchor.left, top: anchor.bottom + 8 });

  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const r = el.getBoundingClientRect();
    const left = Math.min(Math.max(12, anchor.left), window.innerWidth - r.width - 12);
    let top = anchor.bottom + 8;
    if (top + r.height > window.innerHeight - 12) top = Math.max(12, anchor.top - r.height - 8);
    setPos({ left, top });
  }, [anchor, s.id]);

  useEffect(() => {
    const away = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node) && !(e.target as HTMLElement).closest?.("[role=treeitem]")) onClose();
    };
    document.addEventListener("mousedown", away);
    return () => document.removeEventListener("mousedown", away);
  }, [onClose]);

  const bad = s.error || s.endedOnError;
  const [label, pc] = status(s, running);
  const C = s.kind === "agent" ? Bot : s.kind === "model" ? Sparkles : s.kind === "handoff" ? GitFork : Wrench;
  const parent = s.parentId ? trace.steps.get(s.parentId) : undefined;
  const cells: [string, string][] = [
    ["Duration", dur(s.end - s.start)],
    ["Started", `+${dur(s.start)}`],
    ["Cost", usd(s.kind === "model" ? s.cost : s.total)],
  ];
  if (s.kind === "model") cells.push(["Tokens in", tok(s.tokensIn)], ["Tokens out", tok(s.tokensOut)], ["Provider", s.provider || "—"]);
  if (s.kind === "agent" || s.kind === "handoff") {
    const kids = s.children;
    cells.push(
      ["Model calls", String(kids.filter((k) => k.kind === "model").length)],
      [s.kind === "handoff" ? "Agents" : "Tool calls", String(kids.filter((k) => (s.kind === "handoff" ? k.kind === "agent" : k.kind === "tool" || k.kind === "handoff")).length)],
      ["Errors", String(kids.filter((k) => k.error || k.endedOnError).length)],
    );
  }
  const cache = s.tokensIn ? s.cacheRead / s.tokensIn : 0;

  return (
    <div ref={ref} role="dialog" aria-label={`Step ${s.label}`} className="fixed z-50 w-[min(310px,calc(100vw-24px))] rounded-xl border border-border bg-card p-3 shadow-2xl" style={pos}>
      <div className="flex items-center gap-2">
        <span className="grid h-[30px] w-[30px] flex-none place-items-center rounded-lg border border-border" style={{ background: `color-mix(in srgb, ${bad ? "hsl(var(--destructive))" : color} 18%, transparent)`, color: bad ? "hsl(var(--destructive))" : color }}>
          <C className="h-4 w-4" aria-hidden />
        </span>
        <div className="min-w-0">
          <div className="truncate text-sm font-semibold">{s.label}</div>
          {s.detail && <div className="truncate text-xs text-muted-foreground">{s.detail}</div>}
        </div>
        <span className="flex-none whitespace-nowrap rounded-full px-2 text-[11.5px] font-medium" style={{ color: pc, background: `color-mix(in srgb, ${pc} 16%, transparent)` }}>{label}</span>
        <button type="button" onClick={onClose} aria-label="Close" className="ml-auto grid h-[26px] w-[26px] flex-none place-items-center rounded-full border border-border text-muted-foreground hover:bg-muted">
          <X className="h-3 w-3" />
        </button>
      </div>
      <div className="my-2.5 grid grid-cols-3 gap-x-2 gap-y-2.5 rounded-lg bg-muted/60 px-3 py-2.5">
        {cells.map(([k, v]) => (
          <div key={k} className="min-w-0">
            <div className="text-[11.5px] text-muted-foreground">{k}</div>
            <div className="truncate text-[13.5px] font-medium tabular-nums">{v}</div>
          </div>
        ))}
        {s.kind === "model" && (
          <div className="col-span-3">
            <div className="text-[11.5px] text-muted-foreground">Cache: {Math.round(cache * 100)}% of the input read back, {tok(s.cacheWrite)} written</div>
            <div className="mt-1.5 h-[5px] overflow-hidden rounded-full bg-border">
              <i className="block h-full bg-primary" style={{ width: `${(cache * 100).toFixed(1)}%` }} />
            </div>
          </div>
        )}
      </div>
      {parent && (
        <Section title={s.kind === "agent" ? "Started by" : "Agent"}>{parent.kind === "handoff" ? `${parent.label} (${trace.steps.get(parent.parentId ?? "")?.label ?? ""})` : parent.label}</Section>
      )}
      {s.kind === "tool" && <Section title="Tool" mono>{s.detail}</Section>}
      {s.statusMessage && (s.error || s.endedOnError) && (
        <Section title="Error">
          <pre className="whitespace-pre-wrap rounded-md border border-destructive/30 bg-destructive/10 px-2 py-1.5 font-mono text-xs text-destructive">{s.statusMessage}</pre>
        </Section>
      )}
      {s.kind === "model" && <Section title="Input and output" muted>Not stored: content capture is off for this gateway.</Section>}
    </div>
  );
}

function Section({ title, children, mono, muted }: { title: string; children: React.ReactNode; mono?: boolean; muted?: boolean }) {
  return (
    <div className="mt-2">
      <div className="mb-0.5 text-[11.5px] text-muted-foreground">{title}</div>
      <div className={cn("break-words text-[13px]", mono && "font-mono text-[12.5px]", muted && "italic text-muted-foreground")}>{children}</div>
    </div>
  );
}
