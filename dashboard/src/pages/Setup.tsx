import { useMemo, useState } from "react";
import { useNavigate } from "react-router-dom";
import { AlertCircle, ArrowRight, Check, KeyRound, Loader2, Server, Sparkles, UserRound } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { BrandMark } from "@/components/admin/BrandMark";
import { ProviderCatalogPicker, host } from "@/components/admin/ProviderCatalogPicker";
import { UpstreamModelsPanel } from "@/components/admin/UpstreamModelsPanel";
import { appConfig } from "@/lib/appConfig";
import { useCreateCredential, useCreateProvider, useModels, useProviders } from "@/lib/api/config";
import type { CatalogProvider } from "@/lib/api/providerCatalog";
import { MIN_PASSWORD, useCreateAccount, useFinishSetup, useSetupState } from "@/lib/api/setup";
import { fillParams, paramLabel } from "@/pages/Providers";
import { cn } from "@/lib/utils";

type StepId = "account" | "provider" | "models" | "done";

const STEPS: { id: StepId; title: string; hint: string; icon: typeof UserRound }[] = [
  { id: "account", title: "Your account", hint: "Sign in with a password", icon: UserRound },
  { id: "provider", title: "A provider", hint: "Where calls go, with its key", icon: Server },
  { id: "models", title: "Its models", hint: "What your apps can call", icon: Sparkles },
  { id: "done", title: "Ready", hint: "Make your first call", icon: Check },
];

const USERNAME = /^[a-z0-9._@-]{3,64}$/;

function Problem({ children }: { children: React.ReactNode }) {
  return (
    <p role="alert" className="flex gap-2 rounded-lg bg-destructive/10 px-3 py-2 text-sm text-destructive">
      <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" /> {children}
    </p>
  );
}

function StepHeader({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div className="mb-6 space-y-1.5">
      <h2 className="text-lg font-semibold tracking-tight">{title}</h2>
      <p className="text-sm text-muted-foreground">{children}</p>
    </div>
  );
}

function Footer({ onSkip, skipLabel = "Skip this step", children }: { onSkip?: () => void; skipLabel?: string; children?: React.ReactNode }) {
  return (
    <div className="mt-8 flex items-center justify-between gap-3 border-t border-border pt-5">
      {onSkip ? (
        <Button type="button" variant="ghost" size="sm" className="text-muted-foreground" onClick={onSkip}>
          {skipLabel}
        </Button>
      ) : (
        <span />
      )}
      <div className="flex items-center gap-2">{children}</div>
    </div>
  );
}

function AccountStep({ hasAccount, onNext }: { hasAccount: boolean; onNext: (created: boolean) => void }) {
  const create = useCreateAccount();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState<string | null>(null);
  const name = username.trim().toLowerCase();

  if (hasAccount) {
    return (
      <>
        <StepHeader title="Your account">The dashboard already has its account: sign in with it next time.</StepHeader>
        <p className="flex items-center gap-2 text-sm">
          <Check className="h-4 w-4 text-emerald-500" /> Password sign-in is on.
        </p>
        <Footer>
          <Button onClick={() => onNext(false)} className="gap-1.5">
            Continue <ArrowRight className="h-4 w-4" />
          </Button>
        </Footer>
      </>
    );
  }

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    if (!USERNAME.test(name)) return setError("The username takes 3 to 64 characters: letters, digits and . _ @ -");
    if (password.length < MIN_PASSWORD) return setError(`The password needs at least ${MIN_PASSWORD} characters.`);
    if (password !== confirm) return setError("The two passwords differ.");
    try {
      await create.mutateAsync({ username: name, password });
      onNext(true);
    } catch (exc) {
      setError((exc as Error).message);
    }
  };

  return (
    <form onSubmit={submit} noValidate>
      <StepHeader title="Create your account">
        You will sign in to this dashboard with it. The admin key keeps working for scripts and as a way back in.
      </StepHeader>
      <div className="grid max-w-sm gap-4">
        {error && <Problem>{error}</Problem>}
        <div className="grid gap-1.5">
          <Label htmlFor="setup-username">Username</Label>
          <Input id="setup-username" autoComplete="username" spellCheck={false} autoFocus value={username} onChange={(e) => setUsername(e.target.value)} placeholder="admin" />
        </div>
        <div className="grid gap-1.5">
          <Label htmlFor="setup-password">Password</Label>
          <Input id="setup-password" type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
          <p className={cn("text-xs", password.length >= MIN_PASSWORD ? "text-emerald-500" : "text-muted-foreground")}>
            {password.length >= MIN_PASSWORD ? "Long enough." : `At least ${MIN_PASSWORD} characters (${password.length} so far).`}
          </p>
        </div>
        <div className="grid gap-1.5">
          <Label htmlFor="setup-confirm">Confirm the password</Label>
          <Input id="setup-confirm" type="password" autoComplete="new-password" value={confirm} onChange={(e) => setConfirm(e.target.value)} />
        </div>
      </div>
      <Footer onSkip={() => onNext(false)}>
        <Button type="submit" disabled={create.isPending} className="gap-1.5">
          {create.isPending && <Loader2 className="h-4 w-4 animate-spin" />} Create the account
        </Button>
      </Footer>
    </form>
  );
}

function ProviderStep({ onNext, onSkip }: { onNext: (slug: string, name: string) => void; onSkip: () => void }) {
  const createProvider = useCreateProvider();
  const createCredential = useCreateCredential();
  const [picked, setPicked] = useState<CatalogProvider | null>(null);
  const [custom, setCustom] = useState(false);
  const [key, setKey] = useState("");
  const [params, setParams] = useState<Record<string, string>>({});
  const [error, setError] = useState<string | null>(null);
  const busy = createProvider.isPending || createCredential.isPending;
  const providers = useProviders();
  const connected = (providers.data?.rows ?? []).filter((p) => !p.archived_at && p.credential_count > 0);

  if (custom) {
    return (
      <>
        <StepHeader title="Your own provider">
          A provider outside the list is added on the Providers page, where you set its address and format. Skip this step and add it there.
        </StepHeader>
        <Footer>
          <Button variant="outline" onClick={() => setCustom(false)}>Back to the list</Button>
          <Button onClick={onSkip}>Skip this step</Button>
        </Footer>
      </>
    );
  }

  if (!picked) {
    return (
      <>
        <StepHeader title="Pick a provider">Its address and format are ready: you only paste its key. A model running on this machine needs none.</StepHeader>
        {connected.length > 0 && (
          <div className="mb-6 grid gap-2">
            <p className="text-xs font-medium uppercase tracking-wide text-muted-foreground">Already connected</p>
            {connected.map((p) => (
              <div key={p.slug} className="flex items-center justify-between gap-3 rounded-lg border border-border px-3 py-2.5">
                <span className="flex items-center gap-2 text-sm">
                  <Check className="h-4 w-4 text-emerald-500" /> {p.name}
                  <span className="text-xs text-muted-foreground">{p.credential_count === 1 ? "1 key" : `${p.credential_count} keys`}</span>
                </span>
                <Button size="sm" variant="outline" onClick={() => onNext(p.slug, p.name)}>
                  Pick its models
                </Button>
              </div>
            ))}
            <p className="pt-2 text-xs font-medium uppercase tracking-wide text-muted-foreground">Or add another</p>
          </div>
        )}
        <ProviderCatalogPicker onPick={(p) => { setPicked(p); setKey(""); setParams({}); setError(null); }} onCustom={() => setCustom(true)} />
        <Footer onSkip={onSkip} />
      </>
    );
  }

  const local = picked.auth === "none";
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    const base = fillParams(picked.base_url, params);
    const missing = base.match(/\{([a-z_]+)\}/)?.[1];
    if (missing) return setError(`Fill in ${paramLabel(missing)} first.`);
    const value = key.trim();
    if (!local && !value) return setError(`Paste your ${picked.name} key: the gateway needs it to call ${picked.name}.`);
    try {
      if (!picked.added) {
        await createProvider.mutateAsync({ slug: picked.slug, name: picked.name, base_url: base || null, compat: picked.compat, env_var: picked.env_var || null, auth_type: "api_key" });
      }
      await createCredential.mutateAsync({ provider_slug: picked.slug, label: `${picked.name} key`, raw_value: value || "no-key-needed" });
      setKey("");
      onNext(picked.slug, picked.name);
    } catch (exc) {
      setError((exc as Error).message);
    }
  };

  return (
    <form onSubmit={submit} noValidate>
      <StepHeader title={picked.name}>
        {local ? (
          <>Runs on your machine at {host(picked.base_url)}. Start it first: it needs no key.</>
        ) : picked.keys_url ? (
          <>
            Get a key at{" "}
            <a className="text-foreground underline underline-offset-2" href={picked.keys_url} target="_blank" rel="noreferrer">
              {host(picked.keys_url)}
            </a>
            , then paste it here. It is stored encrypted and never shown again.
          </>
        ) : (
          <>Paste its key. It is stored encrypted and never shown again.</>
        )}
      </StepHeader>
      <div className="grid max-w-md gap-4">
        {error && <Problem>{error}</Problem>}
        {(picked.params ?? []).map((name) => (
          <div key={name} className="grid gap-1.5">
            <Label htmlFor={`setup-param-${name}`}>{paramLabel(name)}</Label>
            <Input id={`setup-param-${name}`} autoComplete="off" spellCheck={false} value={params[name] ?? ""} onChange={(e) => setParams((prev) => ({ ...prev, [name]: e.target.value.trim() }))} />
          </div>
        ))}
        {!local && (
          <div className="grid gap-1.5">
            <Label htmlFor="setup-key">API key</Label>
            <Input id="setup-key" type="password" autoComplete="off" spellCheck={false} autoFocus value={key} onChange={(e) => setKey(e.target.value)} placeholder={`Your ${picked.name} key`} />
          </div>
        )}
      </div>
      <Footer onSkip={onSkip}>
        <Button type="button" variant="outline" onClick={() => setPicked(null)}>All providers</Button>
        <Button type="submit" disabled={busy} className="gap-1.5">
          {busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <KeyRound className="h-4 w-4" />} Add {picked.name}
        </Button>
      </Footer>
    </form>
  );
}

function ModelsStep({ slug, name, onNext }: { slug: string; name: string; onNext: () => void }) {
  const models = useModels();
  const count = useMemo(() => (models.data?.rows ?? []).filter((m) => m.provider_slug === slug).length, [models.data, slug]);
  return (
    <>
      <StepHeader title={`Models of ${name}`}>
        Tick the models your apps may call. Each one is added with its price, so spend is counted from the first call.
      </StepHeader>
      <UpstreamModelsPanel slug={slug} canAdd />
      <Footer onSkip={onNext}>
        <span className="text-xs text-muted-foreground">{count === 0 ? "No model yet" : count === 1 ? "1 model added" : `${count} models added`}</span>
        <Button onClick={onNext} disabled={count === 0} className="gap-1.5">
          Continue <ArrowRight className="h-4 w-4" />
        </Button>
      </Footer>
    </>
  );
}

function DoneStep({ account, provider, onOpen, busy }: { account: boolean; provider: string | null; onOpen: () => void; busy: boolean }) {
  const models = useModels();
  const count = (models.data?.rows ?? []).length;
  const lines = [
    { ok: account, text: account ? "Password sign-in is on" : "No account yet: sign in with the admin key" },
    { ok: Boolean(provider), text: provider ? `${provider} is connected` : "No provider yet: add one on Providers" },
    { ok: count > 0, text: count > 0 ? `${count} model${count > 1 ? "s" : ""} ready to call` : "No model yet: add them on Models" },
  ];
  return (
    <>
      <StepHeader title="TideRT is ready">Create an API key for your app, then make a call: it shows up in Traces and Usage.</StepHeader>
      <ul className="grid gap-2.5">
        {lines.map((l) => (
          <li key={l.text} className="flex items-center gap-2.5 text-sm">
            <span className={cn("grid h-5 w-5 place-items-center rounded-full", l.ok ? "bg-emerald-500/15 text-emerald-500" : "bg-muted text-muted-foreground")}>
              {l.ok ? <Check className="h-3 w-3" /> : <span className="h-1 w-1 rounded-full bg-current" />}
            </span>
            <span className={l.ok ? "" : "text-muted-foreground"}>{l.text}</span>
          </li>
        ))}
      </ul>
      <Footer>
        <Button onClick={onOpen} disabled={busy} className="gap-1.5">
          {busy && <Loader2 className="h-4 w-4 animate-spin" />} Open the dashboard <ArrowRight className="h-4 w-4" />
        </Button>
      </Footer>
    </>
  );
}

export default function Setup() {
  const navigate = useNavigate();
  const state = useSetupState();
  const finish = useFinishSetup();
  const [step, setStep] = useState<StepId>("account");
  const [provider, setProvider] = useState<{ slug: string; name: string } | null>(null);
  const [accountMade, setAccountMade] = useState(false);
  const { name } = appConfig().brand;
  const index = STEPS.findIndex((s) => s.id === step);

  const close = async (skipped: boolean) => {
    try {
      await finish.mutateAsync(skipped);
    } finally {
      navigate("/", { replace: true });
    }
  };

  if (state.isLoading) {
    return (
      <div className="grid min-h-screen place-items-center bg-background">
        <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
      </div>
    );
  }
  const hasAccount = Boolean(state.data?.has_account) || accountMade;

  return (
    <div className="min-h-screen bg-background">
      <header className="flex h-14 items-center justify-between border-b border-border px-6">
        <div className="flex items-center gap-2.5">
          <BrandMark className="h-7 w-7" />
          <span className="text-sm font-semibold tracking-tight">{name}</span>
          <span className="text-sm text-muted-foreground">Setup</span>
        </div>
        <Button variant="ghost" size="sm" className="text-muted-foreground" onClick={() => close(true)} disabled={finish.isPending}>
          Skip setup
        </Button>
      </header>
      <main className="mx-auto grid max-w-[1040px] gap-8 px-6 py-10 md:grid-cols-[240px_1fr]">
        <nav aria-label="Setup steps">
          <ol className="grid gap-1">
            {STEPS.map((s, i) => {
              const Icon = s.icon;
              const done = i < index;
              const current = i === index;
              return (
                <li key={s.id}>
                  <div className={cn("flex items-start gap-3 rounded-lg px-3 py-2.5", current && "bg-muted/60")} aria-current={current ? "step" : undefined}>
                    <span className={cn("mt-0.5 grid h-6 w-6 shrink-0 place-items-center rounded-full border text-xs", done ? "border-transparent bg-foreground text-background" : current ? "border-foreground text-foreground" : "border-border text-muted-foreground")}>
                      {done ? <Check className="h-3.5 w-3.5" /> : <Icon className="h-3.5 w-3.5" />}
                    </span>
                    <span className="grid">
                      <span className={cn("text-sm font-medium", !current && !done && "text-muted-foreground")}>{s.title}</span>
                      <span className="text-xs text-muted-foreground">{s.hint}</span>
                    </span>
                  </div>
                </li>
              );
            })}
          </ol>
        </nav>
        <section className="surface rounded-xl border border-border p-6 md:p-8">
          {step === "account" && <AccountStep hasAccount={hasAccount} onNext={(created) => { if (created) setAccountMade(true); setStep("provider"); }} />}
          {step === "provider" && <ProviderStep onNext={(slug, n) => { setProvider({ slug, name: n }); setStep("models"); }} onSkip={() => setStep("done")} />}
          {step === "models" && provider && <ModelsStep slug={provider.slug} name={provider.name} onNext={() => setStep("done")} />}
          {step === "done" && <DoneStep account={hasAccount} provider={provider?.name ?? null} onOpen={() => close(false)} busy={finish.isPending} />}
        </section>
      </main>
    </div>
  );
}
