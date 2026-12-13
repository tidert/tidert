import { useState } from "react";
import { GatewayApiError } from "@/lib/api/client";
import { Paged } from "@/components/admin/Paged";
import { useCallContent } from "@/lib/api/traces";
import { diffMessages, readInput, readOutput, toolExchange } from "@/lib/traces/content";
import { fieldsOf, findToolDef, readToolDefs, shapeOf, validateArgs, type Issue, type ToolDef } from "@/lib/traces/schema";
import type { Step, Trace } from "@/lib/traces/tree";
import { cn } from "@/lib/utils";

function siblingsModels(trace: Trace, s: Step): Step[] {
  const parent = s.parentId ? trace.steps.get(s.parentId) : undefined;
  return (parent?.children ?? []).filter((c) => c.kind === "model").sort((a, b) => a.start - b.start);
}

const OFF = "Not kept: this gateway does not store what model calls receive and answer (TIDE_GATEWAY_TRACES_CONTENT), or the calls are past the retention.";

function Long({ text, limit = 400, mono }: { text: string; limit?: number; mono?: boolean }) {
  const [all, setAll] = useState(false);
  const long = text.length > limit;
  return (
    <div>
      <p className={cn("whitespace-pre-wrap break-words text-[12px] leading-5", mono && "font-mono text-[11.5px]")}>{long && !all ? `${text.slice(0, limit)}…` : text}</p>
      {long && <button type="button" onClick={() => setAll((a) => !a)} className="text-[11px] text-primary hover:underline">{all ? "Show less" : `Show all (${text.length.toLocaleString()} characters)`}</button>}
    </div>
  );
}

function pretty(args: string): string {
  try {
    return JSON.stringify(JSON.parse(args), null, 2);
  } catch {
    return args;
  }
}

/** A tool's arguments, as the model asked for them, and the result the model then received. */
export function ToolExchange({ trace, step }: { trace: Trace; step: Step }) {
  const [open, setOpen] = useState(false);
  const models = siblingsModels(trace, step);
  const request = [...models].reverse().find((m) => m.start <= step.start);
  const next = models.find((m) => m.start >= step.end - 1);
  const req = useCallContent(trace.id, request?.id ?? "", open && !!request);
  const nxt = useCallContent(trace.id, next?.id ?? "", open && !!next);
  if (!request) return null;
  if (!open) return <button type="button" onClick={() => setOpen(true)} className="text-[12.5px] text-primary hover:underline">Show its schema, its arguments and the result the model received</button>;
  if (req.isLoading || (next && nxt.isLoading)) return <p className="text-[12.5px] text-muted-foreground">Loading…</p>;
  if (req.error instanceof GatewayApiError && req.error.status === 404) return <p className="text-[12.5px] italic text-muted-foreground">{OFF}</p>;
  const callId = String(Object.entries(step.attributes).find(([k]) => k.endsWith("tool.call_id"))?.[1] ?? "");
  const ex = toolExchange(readOutput(req.data?.output ?? ""), nxt.data ? readInput(nxt.data.input)?.messages ?? null : null, callId, step.detail || step.label);
  const def = findToolDef(readToolDefs(req.data?.input ?? ""), step.detail || step.label);
  const issues = ex.args != null && def ? validateArgs(ex.args, def.parameters) : [];
  return (
    <div className="space-y-3">
      <ToolSchema def={def} issues={issues} />
      <div>
        <div className="mb-0.5 flex items-center gap-2 text-[11.5px] text-muted-foreground">
          Arguments
          {def && ex.args != null && (issues.some((i) => i.kind !== "unknown") ? <span className="rounded border border-destructive/40 px-1.5 text-[10.5px] text-destructive">do not match the schema</span> : <span className="rounded border border-emerald-500/40 px-1.5 text-[10.5px] text-emerald-400">match the schema</span>)}
        </div>
        {ex.args != null ? <pre className="max-h-40 overflow-auto whitespace-pre-wrap break-all rounded bg-muted/60 p-2 font-mono text-[11px]">{pretty(ex.args)}</pre> : <p className="text-[12px] text-muted-foreground">Not found in the model's answer.</p>}
        {issues.length > 0 && (
          <ul className="mt-1.5 space-y-0.5">
            {issues.map((i, n) => <li key={n} className={cn("text-[12px]", i.kind === "unknown" ? "text-amber-400" : "text-destructive")}>• {i.message}</li>)}
          </ul>
        )}
      </div>
      <div>
        <div className="mb-0.5 text-[11.5px] text-muted-foreground">Result the model received{ex.result != null ? ` · ${ex.result.length.toLocaleString()} characters` : ""}</div>
        {ex.result != null ? <Long text={ex.result} mono /> : <p className="text-[12px] text-muted-foreground">{next ? "Not found in the next call's messages." : "No later model call in this turn."}</p>}
        {ex.result != null && <ResultShape text={ex.result} />}
      </div>
    </div>
  );
}

const KIND = { added: "text-emerald-400", changed: "text-amber-400", removed: "text-destructive" } as const;

/** What changed in the messages this agent's model received since its previous call: what was added, shortened, rewritten or dropped. */
export function ContextDiff({ trace, step }: { trace: Trace; step: Step }) {
  const [open, setOpen] = useState(false);
  const models = siblingsModels(trace, step);
  const i = models.findIndex((m) => m.id === step.id);
  const prev = i > 0 ? models[i - 1] : undefined;
  const a = useCallContent(trace.id, prev?.id ?? "", open && !!prev);
  const b = useCallContent(trace.id, step.id, open);
  if (!prev) return <p className="text-[12.5px] text-muted-foreground">This is the agent's first model call in this turn.</p>;
  if (!open) return <button type="button" onClick={() => setOpen(true)} className="text-[12.5px] text-primary hover:underline">Show what changed since the agent's previous call</button>;
  if (a.isLoading || b.isLoading) return <p className="text-[12.5px] text-muted-foreground">Loading…</p>;
  if ((a.error instanceof GatewayApiError && a.error.status === 404) || (b.error instanceof GatewayApiError && b.error.status === 404)) return <p className="text-[12.5px] italic text-muted-foreground">{OFF}</p>;
  const before = readInput(a.data?.input ?? "")?.messages ?? [];
  const after = readInput(b.data?.input ?? "")?.messages ?? [];
  const d = diffMessages(before, after);
  const count = (k: string) => d.changes.filter((c) => c.kind === k).length;
  return (
    <div className="space-y-2">
      <p className="text-[12px] text-muted-foreground">
        {d.kept} message{d.kept === 1 ? "" : "s"} unchanged · <span className={KIND.added}>{count("added")} added</span> · <span className={KIND.changed}>{count("changed")} changed</span> · <span className={KIND.removed}>{count("removed")} removed</span>
      </p>
      <ol className="max-h-72 space-y-1.5 overflow-y-auto pr-1">
        {d.changes.map((c) => (
          <li key={`${c.kind}${c.index}`} className="rounded-md border border-border bg-background/50 px-2.5 py-2">
            <div className="mb-1 flex items-center gap-2 font-mono text-[10.5px] uppercase tracking-wider">
              <span className={KIND[c.kind]}>{c.kind === "changed" && c.after < c.before ? "shortened" : c.kind}</span>
              <span className="text-muted-foreground">#{c.index + 1} {c.role}</span>
              <span className="ml-auto normal-case tracking-normal text-muted-foreground">
                {c.kind === "added" ? `${c.after.toLocaleString()} chars` : c.kind === "removed" ? `${c.before.toLocaleString()} chars` : `${c.before.toLocaleString()} → ${c.after.toLocaleString()} chars`}
              </span>
            </div>
            {c.text && <Long text={c.text} limit={240} />}
          </li>
        ))}
      </ol>
    </div>
  );
}

/** The tool as the model saw it: what it is for, and each parameter with its type, whether it is required and what it means. */
function ToolSchema({ def, issues }: { def: ToolDef | undefined; issues: Issue[] }) {
  if (!def) return <p className="text-[12px] text-muted-foreground">This tool was not among the tools the model was offered in this call.</p>;
  const fields = fieldsOf(def.parameters);
  const flagged = new Set(issues.map((i) => i.path));
  return (
    <div>
      <div className="mb-0.5 text-[11.5px] text-muted-foreground">Schema the model saw · {fields.filter((f) => f.depth === 0).length} parameters</div>
      {def.description && <Long text={def.description} limit={220} />}
      {fields.length > 0 ? (
        <Paged rows={fields}>{(page) => (
        <table className="mt-1.5 w-full text-[11.5px]">
          <tbody>
            {page.map((f) => (
              <tr key={f.path} className={cn("border-t border-border/60 align-top", flagged.has(f.path) && "bg-destructive/10")}>
                <td className="py-1 pr-2 font-mono" style={{ paddingLeft: f.depth * 12 }}>
                  {f.path.split(".").pop()}
                  {f.required && <span className="ml-1 text-destructive" title="required">*</span>}
                </td>
                <td className="whitespace-nowrap py-1 pr-2 font-mono text-sky-400/90">{f.enum ? f.enum.map((e) => JSON.stringify(e)).join(" | ") : f.type}</td>
                <td className="py-1 text-muted-foreground">{f.description}</td>
              </tr>
            ))}
          </tbody>
        </table>
        )}</Paged>
      ) : (
        <p className="text-[12px] text-muted-foreground">No parameters.</p>
      )}
    </div>
  );
}

/** The structure of a JSON result, key by key, so a missing or empty field shows at a glance. */
function ResultShape({ text }: { text: string }) {
  const [open, setOpen] = useState(false);
  const shape = shapeOf(text);
  if (!shape?.length) return null;
  if (!open) return <button type="button" onClick={() => setOpen(true)} className="mt-1 text-[11px] text-primary hover:underline">Show the result's structure ({shape.length} fields)</button>;
  return (
    <Paged rows={shape}>{(page) => (
    <table className="mt-1.5 w-full text-[11.5px]">
      <tbody>
        {page.map((f, n) => (
          <tr key={n} className="border-t border-border/60 align-top">
            <td className="py-1 pr-2 font-mono" style={{ paddingLeft: f.depth * 12 }}>{f.path.split(".").pop()}</td>
            <td className="whitespace-nowrap py-1 pr-2 font-mono text-sky-400/90">{f.type}</td>
            <td className={cn("break-all py-1 font-mono", f.sample === "null" || f.sample === '""' ? "text-amber-400" : "text-muted-foreground")}>{f.sample}</td>
          </tr>
        ))}
      </tbody>
    </table>
    )}</Paged>
  );
}
