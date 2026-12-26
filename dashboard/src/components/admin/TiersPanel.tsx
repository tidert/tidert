import { useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { AlertTriangle, KeyRound, Layers, Pencil, Plus, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import {
  AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { docsLink } from "@/components/admin/GetStarted";
import {
  useCreateCredentialCategory, useCredentialCategories, useDeleteCredentialCategory, usePatchCredentialCategory,
  type CredentialCategory, type CredentialCategoryInput,
} from "@/lib/api/categories";
import { GatewayApiError } from "@/lib/api/client";
import type { CredentialRow } from "@/lib/api/config";
import type { Plan } from "@/lib/api/types";
import { cn } from "@/lib/utils";

const secs = (s: number) => (s >= 3600 && s % 3600 === 0 ? `${s / 3600} h` : s >= 120 && s % 60 === 0 ? `${s / 60} min` : `${s} s`);
const ms = (v: number) => secs(Math.round(v / 100) / 10);
const errors = (n: number) => `after ${n} error${n === 1 ? "" : "s"} in a row`;

type Setting = { label: string; value: string; hint: string };

function settingsOf(c: CredentialCategory): Setting[] {
  const out: Setting[] = [
    { label: "Set a key aside", value: errors(c.fails_before_block), hint: "The gateway stops sending calls to a key that keeps failing." },
    { label: "Keep it aside for", value: secs(c.default_cooldown_s), hint: "Then the key comes back on its own." },
    { label: "Keys tried per call", value: `up to ${c.max_attempts}`, hint: "When a key fails, the call moves on to the next one, so the user never sees the error." },
  ];
  if (c.first_token_timeout_ms !== undefined)
    out.push({ label: "Wait for the first word", value: c.first_token_timeout_ms === 0 ? "no limit" : ms(c.first_token_timeout_ms), hint: "A streamed answer that has not started by then moves to the next key." });
  if (c.response_timeout_ms !== undefined)
    out.push({ label: "Longest answer", value: ms(c.response_timeout_ms), hint: "The most a call that is not streamed may take." });
  if (c.auto_race !== undefined)
    out.push({
      label: "Race a second key",
      value: !c.auto_race ? "off" : !c.race_after_ms ? "at once" : `after ${ms(c.race_after_ms)}`,
      hint: "A second key starts beside the first and the first answer wins. Faster, but both may be billed.",
    });
  if (c.max_inflight !== undefined)
    out.push({ label: "Calls at once per key", value: c.max_inflight === 0 ? "no limit" : String(c.max_inflight), hint: "Above it, calls go to the next key." });
  if (c.auth_block_s !== undefined)
    out.push({ label: "Refused key set aside for", value: secs(c.auth_block_s), hint: "A key its provider refuses (401, 403) stops getting calls at once." });
  if (c.out_of_credit_block_s !== undefined)
    out.push({ label: "Key out of credit set aside for", value: secs(c.out_of_credit_block_s), hint: "A key its provider reports out of credit (402) stops getting calls at once." });
  return out;
}

const DEFAULT_SETTINGS: Setting[] = [
  { label: "Set a key aside", value: errors(3), hint: "" },
  { label: "Keep it aside for", value: "30 s", hint: "" },
  { label: "Keys tried per call", value: "up to 3", hint: "" },
];

export function NewTierButton({ size = "sm" }: { size?: "sm" | "default" }) {
  const [open, setOpen] = useState(false);
  const create = useCreateCredentialCategory();
  return (
    <>
      <Button size={size} onClick={() => setOpen(true)}>
        <Plus className="mr-1 h-4 w-4" /> New tier
      </Button>
      <Dialog open={open} onOpenChange={setOpen}>
        {open && (
          <TierDialog
            tier={null}
            onClose={() => setOpen(false)}
            onSave={async (input) => {
              try {
                await create.mutateAsync(input as CredentialCategoryInput);
                toast.success(`Tier ${input.name} created`);
                setOpen(false);
              } catch (e) {
                toast.error(`Could not create the tier: ${errMsg(e)}`);
              }
            }}
          />
        )}
      </Dialog>
    </>
  );
}

export function TiersPanel({ creds, plans }: { creds: CredentialRow[]; plans: Plan[] }) {
  const q = useCredentialCategories();
  const tiers = [...(q.data?.rows ?? [])].sort((a, b) => a.display_order - b.display_order);
  const openPlans = plans.filter((p) => p.allowed_categories == null);
  const untiered = creds.filter((c) => !c.category);
  const noPlanUsers = !plans.some((p) => p.is_default);

  return (
    <div className="space-y-4">
      <div className="surface flex gap-4 rounded-xl p-5">
        <div className="grid h-10 w-10 shrink-0 place-items-center rounded-lg bg-muted">
          <Layers className="h-5 w-5" />
        </div>
        <div className="min-w-0 text-sm">
          <div className="font-medium">A tier groups your provider keys and decides two things</div>
          <ol className="mt-2 space-y-1 text-muted-foreground">
            <li><span className="font-medium text-foreground">1. What happens when one of its keys fails:</span> how fast it is set aside and how many other keys a call tries.</li>
            <li><span className="font-medium text-foreground">2. Which plans may use its keys:</span> a free plan can stay on free keys while paying users get the paid ones.</li>
          </ol>
          <p className="mt-2 text-muted-foreground">
            You do not need tiers to start: a key without a tier follows the default below. Pick a key's tier in the Keys tab.{" "}
            <a href={docsLink("models-and-routing#categories")} target="_blank" rel="noreferrer" className="font-medium text-foreground underline-offset-2 hover:underline">Read more</a>
          </p>
        </div>
      </div>

      {q.isLoading ? (
        <div className="surface rounded-xl p-6 text-sm text-muted-foreground">Loading tiers…</div>
      ) : (
        <div className="grid gap-4 lg:grid-cols-2 2xl:grid-cols-3">
          {tiers.map((t) => (
            <TierCard
              key={t.slug}
              tier={t}
              keys={creds.filter((c) => c.category === t.slug).length}
              plans={plans.filter((p) => p.allowed_categories?.includes(t.slug))}
              openPlans={openPlans.length}
              noPlans={plans.length === 0}
              noPlanUsers={noPlanUsers}
            />
          ))}
          <Card
            title="No tier"
            slug={null}
            description="Keys you have not put in a tier."
            keys={untiered.length}
            plansLine={
              plans.length === 0 ? <span>No plan yet: every user can be served by these keys.</span>
              : openPlans.length ? <PlanList plans={openPlans} suffix="(every plan without a tier restriction)" />
              : noPlanUsers ? <span>Only users without a plan: every plan picks its tiers.</span>
              : <span>None: every plan picks its tiers.</span>
            }
            warn={untiered.length > 0 && plans.length > 0 && openPlans.length === 0 && !noPlanUsers}
            settings={DEFAULT_SETTINGS}
            muted
          />
        </div>
      )}
    </div>
  );
}

function PlanList({ plans, suffix }: { plans: Plan[]; suffix?: string }) {
  return (
    <span>
      {plans.map((p, i) => (
        <span key={p.id}>
          {i > 0 && ", "}
          <Link to={`/plans`} className="font-medium text-foreground hover:underline">{p.name || p.id}</Link>
        </span>
      ))}
      {suffix && <span className="text-muted-foreground"> {suffix}</span>}
    </span>
  );
}

function TierCard({ tier, keys, plans, openPlans, noPlans, noPlanUsers }: { tier: CredentialCategory; keys: number; plans: Plan[]; openPlans: number; noPlans: boolean; noPlanUsers: boolean }) {
  const [editing, setEditing] = useState(false);
  const patch = usePatchCredentialCategory();
  const del = useDeleteCredentialCategory();
  const usable = noPlans || noPlanUsers || plans.length > 0 || openPlans > 0;
  const plansLine = noPlans ? (
    <span>No plan yet: every user can be served by these keys.</span>
  ) : plans.length ? (
    <><PlanList plans={plans} />{openPlans > 0 && <span className="text-muted-foreground">, and every plan without a tier restriction</span>}</>
  ) : openPlans > 0 ? (
    <span>Every plan without a tier restriction. No plan picks this tier by name.</span>
  ) : noPlanUsers ? (
    <span>Only users without a plan. To give them to a plan, tick this tier on it.</span>
  ) : (
    <span>No plan can use these keys yet. Tick this tier on a plan.</span>
  );
  return (
    <>
      <Card
        title={tier.name}
        slug={tier.slug}
        description={tier.description}
        keys={keys}
        plansLine={plansLine}
        warn={keys > 0 && !usable}
        settings={settingsOf(tier)}
        actions={
          <>
            <Button size="sm" variant="ghost" className="h-7 px-2" onClick={() => setEditing(true)} aria-label={`Edit tier ${tier.name}`}>
              <Pencil className="h-3.5 w-3.5" />
            </Button>
            <AlertDialog>
              <AlertDialogTrigger asChild>
                <Button size="sm" variant="ghost" className="h-7 px-2 text-destructive hover:text-destructive" aria-label={`Delete tier ${tier.name}`}>
                  <Trash2 className="h-3.5 w-3.5" />
                </Button>
              </AlertDialogTrigger>
              <AlertDialogContent>
                <AlertDialogHeader>
                  <AlertDialogTitle>Delete the tier {tier.name}?</AlertDialogTitle>
                  <AlertDialogDescription>
                    {keys > 0 ? `Its ${keys} key${keys === 1 ? "" : "s"} will have no tier: they follow the default, and only plans without a tier restriction can use them.` : "No key is in this tier."} No call history is touched.
                  </AlertDialogDescription>
                </AlertDialogHeader>
                <AlertDialogFooter>
                  <AlertDialogCancel>Cancel</AlertDialogCancel>
                  <AlertDialogAction
                    className="bg-destructive hover:bg-destructive/90"
                    onClick={async () => {
                      try {
                        await del.mutateAsync(tier.slug);
                        toast.success(`Tier ${tier.name} deleted`);
                      } catch (e) {
                        toast.error(`Could not delete the tier: ${errMsg(e)}`);
                      }
                    }}
                  >
                    Delete
                  </AlertDialogAction>
                </AlertDialogFooter>
              </AlertDialogContent>
            </AlertDialog>
          </>
        }
      />
      <Dialog open={editing} onOpenChange={setEditing}>
        {editing && (
          <TierDialog
            tier={tier}
            onClose={() => setEditing(false)}
            onSave={async (input) => {
              try {
                const { slug: _slug, ...rest } = input;
                await patch.mutateAsync({ slug: tier.slug, ...rest });
                toast.success(`Tier ${input.name} saved`);
                setEditing(false);
              } catch (e) {
                toast.error(`Could not save the tier: ${errMsg(e)}`);
              }
            }}
          />
        )}
      </Dialog>
    </>
  );
}

function Card({
  title, slug, description, keys, plansLine, warn, settings, actions, muted,
}: {
  title: string; slug: string | null; description?: string; keys: number; plansLine: ReactNode; warn?: boolean; settings: Setting[]; actions?: ReactNode; muted?: boolean;
}) {
  return (
    <section className={cn("surface flex flex-col rounded-xl", muted && "bg-muted/30")} aria-label={`Tier ${title}`}>
      <header className="flex items-start justify-between gap-3 px-5 pt-5">
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <h3 className="truncate text-[15px] font-semibold">{title}</h3>
            {slug && <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground">{slug}</code>}
          </div>
          {description && <p className="mt-1 line-clamp-2 text-[13px] text-muted-foreground">{description}</p>}
        </div>
        {actions && <div className="flex shrink-0 items-center">{actions}</div>}
      </header>

      <div className="mt-4 grid grid-cols-2 gap-px overflow-hidden border-y border-border bg-border text-[13px]">
        <div className="bg-card px-5 py-3">
          <div className="text-xs text-muted-foreground">Keys</div>
          <div className="mt-0.5 flex items-center gap-1.5 font-medium">
            <KeyRound className="h-3.5 w-3.5 text-muted-foreground" />
            {keys}
          </div>
        </div>
        <div className="bg-card px-5 py-3">
          <div className="text-xs text-muted-foreground">Plans that can use them</div>
          <div className={cn("mt-0.5 flex items-start gap-1.5", warn && "text-warning")}>
            {warn && <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />}
            <span className="min-w-0">{plansLine}</span>
          </div>
        </div>
      </div>

      <dl className="divide-y divide-border/70 px-5 pb-2">
        {settings.map((s) => (
          <div key={s.label} className="flex items-baseline justify-between gap-4 py-2.5" title={s.hint || undefined}>
            <dt className="text-[13px] text-muted-foreground">{s.label}</dt>
            <dd className="text-right text-[13px] font-medium tabular-nums">{s.value}</dd>
          </div>
        ))}
      </dl>
    </section>
  );
}

function Field({ label, hint, children }: { label: string; hint: string; children: ReactNode }) {
  return (
    <div>
      <Label className="text-[13px]">{label}</Label>
      <div className="mt-1">{children}</div>
      <p className="mt-1 text-xs text-muted-foreground">{hint}</p>
    </div>
  );
}

function TierDialog({ tier, onClose, onSave }: { tier: CredentialCategory | null; onClose: () => void; onSave: (input: CredentialCategoryInput) => Promise<void> }) {
  const known = useCredentialCategories().data?.rows ?? [];
  const isNew = tier === null;
  const [slug, setSlug] = useState(tier?.slug ?? "");
  const [name, setName] = useState(tier?.name ?? "");
  const [description, setDescription] = useState(tier?.description ?? "");
  const [fails, setFails] = useState(String(tier?.fails_before_block ?? 3));
  const [cooldown, setCooldown] = useState(String(tier?.default_cooldown_s ?? 30));
  const [attempts, setAttempts] = useState(String(tier?.max_attempts ?? 3));
  const advanced = tier ? tier.first_token_timeout_ms !== undefined : known.some((t) => t.first_token_timeout_ms !== undefined);
  const [firstToken, setFirstToken] = useState(String((tier?.first_token_timeout_ms ?? 30000) / 1000));
  const [response, setResponse] = useState(String((tier?.response_timeout_ms ?? 300000) / 1000));
  const [race, setRace] = useState(tier?.auto_race ?? false);
  const [raceAfter, setRaceAfter] = useState(String((tier?.race_after_ms ?? 0) / 1000));
  const [inflight, setInflight] = useState(String(tier?.max_inflight ?? 0));
  const blocks = tier ? tier.auth_block_s !== undefined : known.some((t) => t.auth_block_s !== undefined);
  const [authBlock, setAuthBlock] = useState(String(tier?.auth_block_s ?? 300));
  const [creditBlock, setCreditBlock] = useState(String(tier?.out_of_credit_block_s ?? 3600));
  const valid = /^[a-z0-9_-]{1,32}$/.test(slug) && name.trim().length > 0;
  const num = (v: string, d: number) => (v.trim() === "" || Number.isNaN(Number(v)) ? d : Number(v));

  return (
    <DialogContent className="max-h-[90vh] max-w-xl overflow-y-auto">
      <DialogHeader>
        <DialogTitle>{isNew ? "New tier" : `Edit ${tier?.name}`}</DialogTitle>
        <DialogDescription>
          A tier decides what happens when one of its keys fails, and which plans may use its keys.
        </DialogDescription>
      </DialogHeader>
      <div className="grid gap-4">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Name" hint="Shown in the dashboard.">
            <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="Free keys" />
          </Field>
          <Field label="ID" hint={isNew ? "Lowercase letters, digits, - and _. Cannot change later: plans refer to it." : "Cannot change: plans refer to it."}>
            <Input value={slug} onChange={(e) => setSlug(e.target.value)} placeholder="free" disabled={!isNew} className="font-mono" />
          </Field>
        </div>
        <Field label="Description" hint="Optional: what kind of keys go in this tier.">
          <Input value={description} onChange={(e) => setDescription(e.target.value)} />
        </Field>

        <div className="rounded-lg border border-border p-4">
          <div className="mb-3 text-[13px] font-medium">When a key fails</div>
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label="Errors in a row" hint="Before the key is set aside. 1 sets it aside at once.">
              <Input type="number" min={1} max={100} value={fails} onChange={(e) => setFails(e.target.value)} />
            </Field>
            <Field label="Set aside for (s)" hint="Then it comes back on its own.">
              <Input type="number" min={1} max={86400} value={cooldown} onChange={(e) => setCooldown(e.target.value)} />
            </Field>
            <Field label="Keys tried per call" hint="Before the call gives up.">
              <Input type="number" min={1} max={50} value={attempts} onChange={(e) => setAttempts(e.target.value)} />
            </Field>
          </div>
          {blocks && (
            <div className="mt-4 grid gap-4 sm:grid-cols-2">
              <Field label="Refused key set aside for (s)" hint="Its provider refused it (401, 403): set aside at once, whatever the count of errors.">
                <Input type="number" min={1} max={604800} value={authBlock} onChange={(e) => setAuthBlock(e.target.value)} />
              </Field>
              <Field label="Key out of credit set aside for (s)" hint="Its provider says it has no credit left (402).">
                <Input type="number" min={1} max={604800} value={creditBlock} onChange={(e) => setCreditBlock(e.target.value)} />
              </Field>
            </div>
          )}
        </div>

        {advanced && (
          <div className="rounded-lg border border-border p-4">
            <div className="mb-3 text-[13px] font-medium">How long a key may keep a caller waiting</div>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="First word within (s)" hint="A streamed answer that has not started moves to the next key. 0 means no limit.">
                <Input type="number" min={0} max={600} step="0.1" value={firstToken} onChange={(e) => setFirstToken(e.target.value)} />
              </Field>
              <Field label="Longest answer (s)" hint="For a call that is not streamed. At most the gateway's provider timeout.">
                <Input type="number" min={1} value={response} onChange={(e) => setResponse(e.target.value)} />
              </Field>
              <Field label="Calls at once per key" hint="Above it, calls go to the next key. 0 means no limit.">
                <Input type="number" min={0} max={100000} value={inflight} onChange={(e) => setInflight(e.target.value)} />
              </Field>
              <div>
                <div className="flex items-center justify-between gap-3">
                  <Label htmlFor="tier-race" className="text-[13px]">Race a second key</Label>
                  <Switch id="tier-race" checked={race} onCheckedChange={setRace} />
                </div>
                <p className="mt-1 text-xs text-muted-foreground">The first answer wins and the other call is cancelled. Faster, but a provider may bill the cancelled call.</p>
                {race && (
                  <div className="mt-2">
                    <Field label="Start it after (s)" hint="0 starts both keys together.">
                      <Input type="number" min={0} max={600} step="0.1" value={raceAfter} onChange={(e) => setRaceAfter(e.target.value)} />
                    </Field>
                  </div>
                )}
              </div>
            </div>
          </div>
        )}
      </div>
      <DialogFooter>
        <Button variant="ghost" onClick={onClose}>Cancel</Button>
        <Button
          disabled={!valid}
          onClick={() =>
            onSave({
              slug,
              name: name.trim(),
              description,
              display_order: tier?.display_order ?? 100,
              fails_before_block: num(fails, 3),
              default_cooldown_s: num(cooldown, 30),
              max_attempts: num(attempts, 3),
              ...(advanced
                ? {
                    first_token_timeout_ms: Math.round(num(firstToken, 30) * 1000),
                    response_timeout_ms: Math.round(num(response, 300) * 1000),
                    auto_race: race,
                    race_after_ms: Math.round(num(raceAfter, 0) * 1000),
                    max_inflight: num(inflight, 0),
                  }
                : {}),
              ...(blocks ? { auth_block_s: num(authBlock, 300), out_of_credit_block_s: num(creditBlock, 3600) } : {}),
            })
          }
        >
          Save
        </Button>
      </DialogFooter>
    </DialogContent>
  );
}

function errMsg(e: unknown): string {
  if (e instanceof GatewayApiError) return typeof e.detail === "string" ? e.detail : JSON.stringify(e.detail);
  if (e instanceof Error) return e.message;
  return String(e);
}
