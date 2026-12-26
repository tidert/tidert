import { useEffect, useRef, useState, type PointerEvent as ReactPointerEvent } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { Link } from "react-router-dom";
import { Check, ChevronDown, ChevronUp, Copy, Maximize2, X } from "lucide-react";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@/components/ui/tooltip";
import { Kbd, isEditable } from "@/components/ui/kbd";
import { TraceBody, useTraceView } from "@/components/traces/TraceView";
import type { TraceSummary } from "@/lib/api/traces";
import { cn } from "@/lib/utils";

const KEY = "tide.peek.width";
const MIN = 520;
const DEFAULT = 920;
const maxWidth = () => Math.max(MIN, window.innerWidth - 240);
const clamp = (w: number) => Math.min(maxWidth(), Math.max(MIN, Math.round(w)));

function storedWidth() {
  try {
    const v = Number(localStorage.getItem(KEY));
    return clamp(Number.isFinite(v) && v > 0 ? v : DEFAULT);
  } catch {
    return clamp(DEFAULT);
  }
}

function IconButton({ label, hint, onClick, disabled, children }: { label: string; hint?: string; onClick?: () => void; disabled?: boolean; children: React.ReactNode }) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <button
          type="button"
          aria-label={label}
          onClick={onClick}
          disabled={disabled}
          className="grid h-7 w-7 place-items-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none disabled:opacity-35"
        >
          {children}
        </button>
      </TooltipTrigger>
      <TooltipContent side="bottom" className="flex items-center gap-2">
        {label}
        {hint && <Kbd>{hint}</Kbd>}
      </TooltipContent>
    </Tooltip>
  );
}

function CopyId({ id }: { id: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <button
      type="button"
      onClick={() => void navigator.clipboard?.writeText(id).then(() => { setCopied(true); setTimeout(() => setCopied(false), 1400); })}
      className="inline-flex items-center gap-1 rounded px-1 font-mono text-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
      title="Copy the trace id"
    >
      {id.slice(0, 12)}
      {copied ? <Check className="h-3 w-3 text-success" /> : <Copy className="h-3 w-3" />}
    </button>
  );
}

function PeekContent({ traceId, summary, position, onPrev, onNext, onClose }: { traceId: string; summary?: TraceSummary; position?: { at: number; of: number }; onPrev?: () => void; onNext?: () => void; onClose: () => void }) {
  const view = useTraceView(traceId);
  const { root, who, first, started } = view;
  const title = root?.label ?? summary?.name ?? "Trace";
  const when = started ?? (summary ? new Date(summary.start_ns / 1e6) : null);
  const appId = first?.app_id ?? summary?.app_id;
  const userId = first?.user_id ?? summary?.user_id;

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex h-12 flex-none items-center gap-1 border-b border-border/70 px-3">
        <IconButton label="Previous trace" hint="K" onClick={onPrev} disabled={!onPrev}><ChevronUp className="h-4 w-4" /></IconButton>
        <IconButton label="Next trace" hint="J" onClick={onNext} disabled={!onNext}><ChevronDown className="h-4 w-4" /></IconButton>
        {position && <span className="ml-1 text-xs tabular-nums text-muted-foreground">{position.at} of {position.of}</span>}
        <div className="ml-auto flex items-center gap-1">
          <Tooltip>
            <TooltipTrigger asChild>
              <Link to={`/traces/${view.id}`} className="inline-flex h-7 items-center gap-1.5 rounded-md px-2 text-[13px] text-muted-foreground transition-colors hover:bg-muted hover:text-foreground">
                <Maximize2 className="h-3.5 w-3.5" /> Open
              </Link>
            </TooltipTrigger>
            <TooltipContent side="bottom">Open the full page</TooltipContent>
          </Tooltip>
          <IconButton label="Close" hint="Esc" onClick={onClose}><X className="h-4 w-4" /></IconButton>
        </div>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
        <div className="px-6 pb-8 pt-5">
          <Dialog.Title className="truncate text-xl font-semibold tracking-tight" title={title}>
            {title}
            {root?.detail && <span className="font-normal text-muted-foreground"> · {root.detail}</span>}
          </Dialog.Title>
          <Dialog.Description className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-[13px] text-muted-foreground">
            {userId && (
              <>
                <Link to={`/users/${encodeURIComponent(userId)}`} className="hover:text-foreground">{who || userId}</Link>
                <span aria-hidden>·</span>
              </>
            )}
            {appId && (
              <>
                <Link to={`/apps/${encodeURIComponent(appId)}`} className="hover:text-foreground">{appId}</Link>
                <span aria-hidden>·</span>
              </>
            )}
            {when && <span>{when.toLocaleString()}</span>}
            <CopyId id={view.id} />
          </Dialog.Description>

          <div className="h-5" />
          <TraceBody key={view.id} view={view} />
        </div>
      </div>
    </div>
  );
}

/**
 * A trace opened beside the list, without leaving it: J and K move to the next and the
 * previous trace of the page, Esc closes, the left edge resizes it.
 */
export function TracePeek({ traceId, items, onOpen, onClose }: { traceId: string | null; items: TraceSummary[]; onOpen: (id: string) => void; onClose: () => void }) {
  const [width, setWidth] = useState(storedWidth);
  const drag = useRef<{ x: number; w: number } | null>(null);
  const [dragging, setDragging] = useState(false);
  const at = traceId ? items.findIndex((t) => t.trace_id === traceId) : -1;
  const prev = at > 0 ? items[at - 1] : undefined;
  const next = at >= 0 && at < items.length - 1 ? items[at + 1] : undefined;

  useEffect(() => {
    if (!traceId) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || isEditable(e.target)) return;
      if (e.key === "j" && next) {
        e.preventDefault();
        onOpen(next.trace_id);
      } else if (e.key === "k" && prev) {
        e.preventDefault();
        onOpen(prev.trace_id);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [traceId, next, prev, onOpen]);

  useEffect(() => {
    const onResize = () => setWidth((w) => clamp(w));
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);

  const save = (w: number) => {
    try {
      localStorage.setItem(KEY, String(w));
    } catch {
      return;
    }
  };
  const onDown = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    e.preventDefault();
    e.currentTarget.setPointerCapture(e.pointerId);
    drag.current = { x: e.clientX, w: width };
    setDragging(true);
  };
  const onMove = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (drag.current) setWidth(clamp(drag.current.w - (e.clientX - drag.current.x)));
  };
  const onUp = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (!drag.current) return;
    e.currentTarget.releasePointerCapture(e.pointerId);
    drag.current = null;
    setDragging(false);
    save(width);
  };

  return (
    <Dialog.Root open={!!traceId} onOpenChange={(o) => !o && onClose()} modal={false}>
      <Dialog.Portal>
        <Dialog.Content
          aria-label="Trace preview"
          onOpenAutoFocus={(e) => {
            e.preventDefault();
            (e.currentTarget as HTMLElement | null)?.focus();
          }}
          onInteractOutside={(e) => {
            if ((e.target as HTMLElement | null)?.closest?.("[data-peek-keep]")) e.preventDefault();
          }}
          style={{ "--peek-width": `${width}px` } as React.CSSProperties}
          className={cn(
            "fixed inset-y-0 right-0 z-40 flex w-full flex-col border-l border-border bg-background shadow-[-24px_0_48px_-24px_rgb(0_0_0/0.18)] outline-none md:w-[--peek-width]",
            "data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=open]:slide-in-from-right-1/3 data-[state=closed]:slide-out-to-right-1/3 data-[state=open]:fade-in-0 data-[state=closed]:fade-out-0 data-[state=open]:duration-200 data-[state=closed]:duration-150 ease-out",
          )}
        >
          <div
            role="separator"
            aria-orientation="vertical"
            aria-label="Resize the preview"
            onPointerDown={onDown}
            onPointerMove={onMove}
            onPointerUp={onUp}
            onPointerCancel={onUp}
            onDoubleClick={() => {
              const w = clamp(DEFAULT);
              setWidth(w);
              save(w);
            }}
            className="group/peek absolute inset-y-0 -left-1.5 z-10 hidden w-3 cursor-col-resize touch-none md:block"
          >
            <span className={cn("absolute inset-y-0 left-1/2 w-px -translate-x-1/2 transition-colors", dragging ? "bg-primary" : "bg-transparent group-hover/peek:bg-primary/60")} />
          </div>
          {traceId && (
            <TooltipProvider delayDuration={300}>
            <PeekContent
              traceId={traceId}
              summary={at >= 0 ? items[at] : undefined}
              position={at >= 0 ? { at: at + 1, of: items.length } : undefined}
              onPrev={prev ? () => onOpen(prev.trace_id) : undefined}
              onNext={next ? () => onOpen(next.trace_id) : undefined}
              onClose={onClose}
            />
            </TooltipProvider>
          )}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
