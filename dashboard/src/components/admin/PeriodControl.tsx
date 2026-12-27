import { useState, type ReactNode } from "react";
import type { DateRange } from "react-day-picker";
import { ArrowDownRight, ArrowUpRight, CalendarRange, Check, ChevronDown, ChevronRight, Minus } from "lucide-react";
import { Calendar } from "@/components/ui/calendar";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import type { Change } from "@/lib/delta";
import { PRESETS, usePeriod, type Period, type PresetId } from "@/lib/period";
import { cn } from "@/lib/utils";

/**
 * The period of a page: a preset, or any interval picked on a calendar, and whether the cards compare it with the
 * period of the same length just before. The choice lives in the URL.
 */
export function PeriodControl({
  control,
  presets = ["24h", "7d", "30d", "90d", "1y", "all"],
  compact = false,
}: {
  control: ReturnType<typeof usePeriod>;
  presets?: PresetId[];
  compact?: boolean;
}) {
  const { period, setPreset, setRange, setCompare } = control;
  const [open, setOpen] = useState(false);
  const [picking, setPicking] = useState(false);
  const [range, setRangeDraft] = useState<DateRange | undefined>(period.id === "custom" ? { from: period.from, to: new Date(period.to.getTime() - 1) } : undefined);
  const h = compact ? "h-7" : "h-8";
  const item = (active: boolean) =>
    cn(
      "flex w-full items-center justify-between gap-3 rounded-md px-2.5 py-1.5 text-left text-[13px]",
      active ? "bg-accent font-medium text-foreground" : "text-muted-foreground hover:bg-muted hover:text-foreground",
    );
  return (
    <Popover
      open={open}
      onOpenChange={(o) => {
        setOpen(o);
        if (!o) setPicking(false);
      }}
    >
      <PopoverTrigger asChild>
        <button
          type="button"
          aria-label={`Period: ${period.label}`}
          className={cn("inline-flex items-center gap-2 rounded-md border border-border px-2.5 text-[13px] font-medium text-foreground hover:bg-muted", h)}
        >
          <CalendarRange className="hidden h-3.5 w-3.5 text-muted-foreground sm:block" />
          <span className="whitespace-nowrap first-letter:uppercase">{period.label}</span>
          {period.compare && period.id !== "all" && <span className="hidden whitespace-nowrap text-muted-foreground sm:inline">vs previous</span>}
          <ChevronDown className={cn("h-3.5 w-3.5 text-muted-foreground transition-transform", open && "rotate-180")} />
        </button>
      </PopoverTrigger>
      <PopoverContent align="end" sideOffset={6} className="w-auto p-0">
        <div className="flex">
          <div className="flex w-48 flex-col p-1.5">
            <div role="group" aria-label="Period" className="flex flex-col gap-0.5">
              {PRESETS.filter((p) => presets.includes(p.id)).map((p) => (
                <button
                  key={p.id}
                  type="button"
                  aria-pressed={period.id === p.id}
                  onClick={() => {
                    setPreset(p.id);
                    setOpen(false);
                    setPicking(false);
                  }}
                  className={item(period.id === p.id)}
                >
                  {p.label}
                  {period.id === p.id && <Check className="h-3.5 w-3.5" />}
                </button>
              ))}
              <button type="button" aria-pressed={period.id === "custom"} onClick={() => setPicking((v) => !v)} className={item(period.id === "custom" || picking)}>
                Custom
                <ChevronRight className={cn("h-3.5 w-3.5 transition-transform", picking && "rotate-180")} />
              </button>
            </div>
            {period.id !== "all" && (
              <label className="mt-1.5 flex cursor-pointer select-none items-center justify-between gap-3 border-t border-border px-2.5 pb-1 pt-2.5 text-[13px] text-muted-foreground">
                vs previous
                <input type="checkbox" className="h-3.5 w-3.5 accent-[hsl(var(--foreground))]" checked={period.compare} onChange={(e) => setCompare(e.target.checked)} />
              </label>
            )}
          </div>
          {picking && (
            <div className="border-l border-border">
              <Calendar mode="range" numberOfMonths={2} selected={range} onSelect={setRangeDraft} defaultMonth={range?.from ?? new Date(Date.now() - 30 * 86_400_000)} disabled={{ after: new Date() }} />
              <div className="flex items-center justify-between gap-3 border-t border-border px-3 py-2 text-xs">
                <span className="text-muted-foreground">
                  {range?.from ? `${range.from.toLocaleDateString([], { day: "numeric", month: "short" })} – ${(range.to ?? range.from).toLocaleDateString([], { day: "numeric", month: "short", year: "numeric" })}` : "Pick the first and the last day"}
                </span>
                <button
                  type="button"
                  disabled={!range?.from}
                  onClick={() => {
                    if (!range?.from) return;
                    setRange(range.from, range.to ?? range.from);
                    setOpen(false);
                    setPicking(false);
                  }}
                  className="rounded-md bg-foreground px-3 py-1 font-medium text-background disabled:opacity-40"
                >
                  Apply
                </button>
              </div>
            </div>
          )}
        </div>
      </PopoverContent>
    </Popover>
  );
}

const TONE = { good: "text-success", bad: "text-destructive", neutral: "text-muted-foreground" } as const;

/** One line under a card's number: how it moved since the previous period, its colour saying whether that is good. */
export function DeltaLine({ change, period, before, inline = false, compact = false }: { change: Change; period: Period; before?: string; inline?: boolean; compact?: boolean }) {
  if (!period.compare) return null;
  const versus = period.previousLabel ? `vs ${period.previousLabel}` : "";
  const title = before !== undefined ? `Before: ${before}${period.previousLabel ? ` (${period.previousLabel})` : ""}` : versus || undefined;
  let body: ReactNode;
  switch (change.kind) {
    case "unknown":
      body = <span className="text-muted-foreground">{change.reason === "loading" ? "…" : "no earlier data"}</span>;
      break;
    case "few":
      body = <span className="text-muted-foreground">too few to compare</span>;
      break;
    case "same":
      body = <span className="inline-flex shrink-0 items-center gap-1 whitespace-nowrap text-muted-foreground"><Minus className="h-3 w-3" />no change</span>;
      break;
    case "new":
      body = <span className={cn("inline-flex shrink-0 items-center gap-1 whitespace-nowrap font-medium", TONE[change.tone])}><ArrowUpRight className="h-3 w-3" />new</span>;
      break;
    case "change": {
      const Arrow = change.up ? ArrowUpRight : ArrowDownRight;
      body = <span className={cn("inline-flex shrink-0 items-center gap-0.5 whitespace-nowrap font-medium tabular-nums", TONE[change.tone])}><Arrow className="h-3 w-3" />{change.text}</span>;
      break;
    }
  }
  return (
    <span title={title} className={cn("min-w-0 items-center gap-1.5 text-xs", inline ? "inline-flex" : "mt-1 flex", compact && "overflow-hidden whitespace-nowrap [&>span]:truncate")}>
      {body}
      {versus && !inline && !compact && change.kind !== "unknown" && change.kind !== "few" && <span className="truncate text-muted-foreground">{versus}</span>}
    </span>
  );
}
