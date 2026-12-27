import { ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { BookOpen, ChevronRight } from 'lucide-react';
import { useHeaderSlots } from './HeaderSlots';
import { appConfig } from '@/lib/appConfig';
import { cn } from '@/lib/utils';

export function PageContainer({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={cn('mx-auto w-full max-w-[1490px] px-8 pb-12 pt-6', className)}>{children}</div>;
}

export function SectionHeader({
  eyebrow,
  title,
  label,
  description,
  docs,
  action,
}: {
  eyebrow?: string;
  title?: string;
  label?: string;
  description?: string;
  docs?: string;
  action?: ReactNode;
}) {
  const base = appConfig().brand.docs_url;
  const docsHref = docs && base ? `${base.replace(/\/+$/, '')}/${docs}` : undefined;
  const slots = useHeaderSlots();
  if (title && slots?.actions) {
    return (
      <>
        <h1 className="sr-only">{title}</h1>
        {slots.crumb && title !== slots.section && createPortal(
          <>
            {slots.section && <ChevronRight className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />}
            <span className="truncate" title={description}>{title}</span>
          </>,
          slots.crumb,
        )}
        {createPortal(
          <>
            {action}
            {docsHref && (
              <a
                href={docsHref}
                target="_blank"
                rel="noreferrer"
                title={description}
                aria-label="Docs"
                className="flex h-8 items-center gap-1.5 rounded-md border border-border px-2 text-[13px] font-medium text-muted-foreground hover:bg-muted hover:text-foreground sm:px-2.5"
              >
                <BookOpen className="h-3.5 w-3.5 sm:hidden" />
                <span className="hidden sm:inline">Docs</span>
              </a>
            )}
          </>,
          slots.actions,
        )}
      </>
    );
  }
  if (!title) {
    return (
      <>
        {label && <h2 className="sr-only">{label}</h2>}
        {action && <div className="mb-4 flex justify-end gap-2">{action}</div>}
      </>
    );
  }
  return (
    <div className="mb-6 flex items-start justify-between gap-4">
      <div className="min-w-0">
        {eyebrow && <div className="mb-1 text-xs font-medium text-muted-foreground">{eyebrow}</div>}
        <h1 className="text-2xl font-semibold tracking-tight">{title}</h1>
        {(description || docsHref) && (
          <p className="mt-1 text-sm text-muted-foreground">
            {description}
            {docsHref && (
              <>
                {description && " "}
                <a href={docsHref} target="_blank" rel="noreferrer" className="font-medium text-primary hover:underline">
                  Docs
                </a>
              </>
            )}
          </p>
        )}
      </div>
      {action && <div className="flex shrink-0 items-center gap-2">{action}</div>}
    </div>
  );
}

export function StatCard({
  label,
  value,
  hint,
  accent,
  delta,
  compact = false,
  title,
}: {
  label: string;
  value: string | number;
  hint?: string;
  /** Narrower: smaller number, one line of hint cut with an ellipsis (its full text on hover). */
  compact?: boolean;
  /** Shown on hover over the whole card, to say more than its short hint. */
  title?: string;
  accent?: 'primary' | 'accent' | 'warning' | 'destructive';
  /** How the number moved since the previous period (a DeltaLine). */
  delta?: ReactNode;
}) {
  const accentClass =
    accent === 'primary'
      ? 'text-primary'
      : accent === 'accent'
        ? 'text-accent-foreground'
        : accent === 'warning'
          ? 'text-warning'
          : accent === 'destructive'
            ? 'text-destructive'
            : 'text-foreground';

  return (
    <div role="group" aria-label={label} title={title} className={cn('surface min-w-0 rounded-xl', compact ? 'p-3.5' : 'p-4')}>
      <div className="truncate text-xs font-medium text-muted-foreground">{label}</div>
      <div className={cn('mt-2 font-semibold tabular-nums', compact ? 'truncate text-lg' : 'text-2xl', accentClass)}>{value}</div>
      {delta}
      {hint && <div title={compact && !title ? hint : undefined} className={cn('mt-1 text-xs text-muted-foreground', compact && 'truncate')}>{hint}</div>}
    </div>
  );
}
