import { ReactNode, useState } from "react";
import { Link } from "react-router-dom";
import { ArrowRight, BookOpen, Check, Copy, Plus } from "lucide-react";
import { appConfig } from "@/lib/appConfig";
import { cn } from "@/lib/utils";

export type GetStartedStep = {
  title: string;
  body?: ReactNode;
  done?: boolean;
  to?: string;
  cta?: string;
};

export type GetStartedFeature = {
  icon: React.ComponentType<{ className?: string }>;
  title: string;
  text: string;
};

export function FeatureGrid({ features, columns = 2 }: { features: GetStartedFeature[]; columns?: 1 | 2 }) {
  return (
    <div className={cn("grid gap-2", columns === 2 && "sm:grid-cols-2")}>
      {features.map((f) => (
        <div key={f.title} className="flex gap-3 rounded-lg bg-muted/50 p-3.5 text-left">
          <div className="grid h-8 w-8 shrink-0 place-items-center rounded-md bg-background text-foreground shadow-[0_0_0_1px_hsl(var(--border))]">
            <f.icon className="h-4 w-4" />
          </div>
          <div className="min-w-0">
            <div className="text-[13px] font-medium text-foreground">{f.title}</div>
            <div className="mt-0.5 text-[12.5px] leading-snug text-muted-foreground">{f.text}</div>
          </div>
        </div>
      ))}
    </div>
  );
}

export function docsLink(path?: string) {
  const base = appConfig().brand.docs_url;
  return path && base ? `${base.replace(/\/+$/, "")}/${path}` : undefined;
}

export function CopyBlock({ code }: { code: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="group relative mt-3 rounded-lg bg-muted/60 text-left">
      <pre className="overflow-x-auto px-4 py-3 font-mono text-[12px] leading-relaxed text-foreground">{code}</pre>
      <button
        type="button"
        onClick={() => {
          void navigator.clipboard?.writeText(code);
          setCopied(true);
          setTimeout(() => setCopied(false), 1500);
        }}
        aria-label="Copy"
        className="absolute right-2 top-2 grid h-7 w-7 place-items-center rounded-md bg-background/80 text-muted-foreground opacity-0 transition hover:text-foreground group-hover:opacity-100 focus-visible:opacity-100"
      >
        {copied ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
      </button>
    </div>
  );
}

export function GetStarted({
  icon: Icon,
  title,
  description,
  steps,
  features,
  action,
  docs,
  children,
  className,
}: {
  icon: React.ComponentType<{ className?: string }>;
  title: string;
  description: ReactNode;
  steps?: GetStartedStep[];
  features?: GetStartedFeature[];
  action?: ReactNode;
  docs?: string;
  children?: ReactNode;
  className?: string;
}) {
  const href = docsLink(docs);
  const next = steps?.findIndex((s) => !s.done) ?? -1;
  return (
    <div className={cn("flex justify-center py-10", className)}>
      <div className={cn("surface relative w-full overflow-hidden rounded-2xl", steps && features ? "max-w-4xl" : features ? "max-w-3xl" : "max-w-xl")}>
        <div
          aria-hidden
          className="pointer-events-none absolute inset-x-0 top-0 h-40 opacity-60 [background-image:radial-gradient(hsl(var(--border))_1px,transparent_1px)] [background-size:14px_14px] [mask-image:linear-gradient(to_bottom,black,transparent)]"
        />
        <div className="relative p-8">
        <div className="flex flex-col items-center text-center">
          <div className="grid h-12 w-12 place-items-center rounded-xl bg-background text-foreground shadow-[0_0_0_1px_hsl(var(--border)),0_8px_24px_-12px_hsl(var(--foreground)/0.35)]">
            <Icon className="h-5 w-5" />
          </div>
          <h2 className="mt-5 text-lg font-semibold tracking-tight">{title}</h2>
          <p className="mt-1.5 max-w-lg text-sm text-muted-foreground">{description}</p>
        </div>

        {(() => {
          const list = steps && steps.length > 0 ? (
            <ol className="space-y-1">
            {steps.map((s, i) => {
              const current = i === next;
              return (
                <li
                  key={s.title}
                  className={cn("flex gap-3 rounded-lg px-3 py-2.5", current && "bg-muted/60")}
                >
                  <span
                    className={cn(
                      "mt-0.5 grid h-5 w-5 shrink-0 place-items-center rounded-full text-[11px] font-semibold",
                      s.done ? "bg-foreground text-background" : current ? "border border-foreground text-foreground" : "border border-border text-muted-foreground",
                    )}
                  >
                    {s.done ? <Check className="h-3 w-3" /> : i + 1}
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center justify-between gap-3">
                      <span className={cn("text-sm font-medium", s.done && "text-muted-foreground line-through decoration-muted-foreground/50")}>
                        {s.title}
                      </span>
                      {s.to && !s.done && (
                        <Link
                          to={s.to}
                          className={cn(
                            "inline-flex shrink-0 items-center gap-1 text-[13px] font-medium",
                            current ? "text-foreground hover:underline" : "text-muted-foreground hover:text-foreground",
                          )}
                        >
                          {s.cta ?? "Open"} <ArrowRight className="h-3.5 w-3.5" />
                        </Link>
                      )}
                    </div>
                    {s.body && current && <div className="mt-1 text-[13px] text-muted-foreground">{s.body}</div>}
                  </div>
                </li>
              );
            })}
          </ol>
          ) : null;
          const grid = features && features.length > 0 ? <FeatureGrid features={features} columns={list ? 1 : 2} /> : null;
          if (list && grid) {
            return (
              <div className="mt-7 grid gap-6 md:grid-cols-[1.15fr_1fr]">
                <div>
                  <div className="mb-2 px-3 text-[11px] font-medium uppercase tracking-wider text-muted-foreground">Steps</div>
                  {list}
                  {children}
                </div>
                <div>
                  <div className="mb-2 text-[11px] font-medium uppercase tracking-wider text-muted-foreground">What you will see</div>
                  {grid}
                </div>
              </div>
            );
          }
          return (
            <>
              {grid && <div className="mt-7">{grid}</div>}
              {list && <div className="mt-6">{list}</div>}
              {children}
            </>
          );
        })()}


        {(action || href) && (
          <div className="mt-7 flex items-center justify-center gap-2">
            {action}
            {href && (
              <a
                href={href}
                target="_blank"
                rel="noreferrer"
                className="inline-flex h-8 items-center gap-1.5 rounded-md border border-border bg-background px-3 text-[13px] font-medium text-foreground hover:bg-muted"
              >
                <BookOpen className="h-3.5 w-3.5" /> Read the docs
              </a>
            )}
          </div>
        )}
        </div>
      </div>
    </div>
  );
}

export function PrimaryLink({ to, children }: { to: string; children: ReactNode }) {
  return (
    <Link to={to} className="inline-flex h-8 items-center gap-1.5 rounded-md bg-foreground px-3 text-[13px] font-medium text-background hover:opacity-90">
      {children} <ArrowRight className="h-3.5 w-3.5" />
    </Link>
  );
}

export function PrimaryButton({ onClick, children }: { onClick: () => void; children: ReactNode }) {
  return (
    <button type="button" onClick={onClick} className="inline-flex h-8 items-center gap-1.5 rounded-md bg-foreground px-3 text-[13px] font-medium text-background hover:opacity-90">
      <Plus className="h-3.5 w-3.5" /> {children}
    </button>
  );
}
