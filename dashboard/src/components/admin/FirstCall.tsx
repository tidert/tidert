import { useState } from "react";
import { Link } from "react-router-dom";
import { ArrowRight, Check, KeyRound, Loader2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { BrandMark } from "@/components/admin/BrandMark";
import { CopyBlock, docsLink } from "@/components/admin/GetStarted";
import { useProviders, useModels } from "@/lib/api/config";
import { useAdminApiKeys, useCreateApiKey } from "@/lib/api/apiKeys";
import { getApiBaseUrl } from "@/lib/api/client";
import { appConfig } from "@/lib/appConfig";
import { cn } from "@/lib/utils";

function Line({ ok, children }: { ok: boolean; children: React.ReactNode }) {
  return (
    <li className="flex items-center gap-2.5 text-sm">
      <span className={cn("grid h-5 w-5 shrink-0 place-items-center rounded-full", ok ? "bg-success/15 text-success" : "bg-muted text-muted-foreground")}>
        {ok ? <Check className="h-3 w-3" /> : <span className="h-1 w-1 rounded-full bg-current" />}
      </span>
      <span className={ok ? "" : "text-muted-foreground"}>{children}</span>
    </li>
  );
}

function Way({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section aria-label={title} className="flex min-w-0 flex-col rounded-xl border border-border bg-muted/30 p-4 text-left">
      <h3 className="text-sm font-medium">{title}</h3>
      {children}
    </section>
  );
}

function FromCode({ model }: { model: string }) {
  const keys = useAdminApiKeys();
  const create = useCreateApiKey();
  const [token, setToken] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const hasKey = (keys.data?.length ?? 0) > 0;
  const curl = (key: string) => `curl ${getApiBaseUrl()}/v1/chat/completions \\
  -H "Authorization: Bearer ${key}" \\
  -H "Content-Type: application/json" \\
  -d '{"model": "${model}", "messages": [{"role": "user", "content": "Hello"}]}'`;
  if (token) {
    return (
      <>
        <p className="mt-1 text-xs text-muted-foreground">The key is in the command and shown only here: keep it, it stays listed on API Keys.</p>
        <CopyBlock code={curl(token)} />
      </>
    );
  }
  if (hasKey) {
    return (
      <>
        <p className="mt-1 text-xs text-muted-foreground">With one of your API keys in TIDE_KEY, any OpenAI SDK works the same way.</p>
        <CopyBlock code={curl("$TIDE_KEY")} />
      </>
    );
  }
  return (
    <>
      <p className="mt-1 text-xs text-muted-foreground">It needs an API key. Create one: it goes into a command ready to paste in a terminal.</p>
      {error && <p className="mt-2 text-xs text-destructive">{error}</p>}
      <div className="mt-3">
        <Button
          variant="outline"
          size="sm"
          className="gap-1.5"
          disabled={create.isPending}
          onClick={async () => {
            setError(null);
            try {
              setToken((await create.mutateAsync({ name: "first app" })).token);
            } catch (e) {
              setError((e as Error).message);
            }
          }}
        >
          {create.isPending ? <Loader2 className="h-4 w-4 animate-spin" /> : <KeyRound className="h-4 w-4" />} Create an API key
        </Button>
      </div>
    </>
  );
}

export function FirstCall() {
  const providers = useProviders();
  const models = useModels();
  const { name } = appConfig().brand;
  const providerCount = providers.data?.count ?? 0;
  const modelRows = models.data?.rows ?? [];
  const loading = providers.isLoading || models.isLoading;
  const ready = providerCount > 0 && modelRows.length > 0;
  const model = modelRows[0]?.alias ?? "";
  const docs = docsLink("get-started");

  return (
    <div className="flex justify-center py-10">
      <div className="surface w-full max-w-3xl rounded-2xl p-8">
        <div className="flex flex-col items-center text-center">
          <BrandMark className="h-10 w-10" />
          <h2 className="mt-5 text-lg font-semibold tracking-tight">{ready ? "Your gateway is ready" : `Finish setting up ${name}`}</h2>
          <p className="mt-1.5 max-w-lg text-sm text-muted-foreground">
            {ready
              ? "Send it a first call. This page fills in by itself as soon as it goes through."
              : "Spend, users and traces show up here once a call has gone through the gateway. It needs a provider and a model first."}
          </p>
        </div>

        {loading ? null : ready ? (
          <>
            <div className="mt-7 grid gap-3 md:grid-cols-2">
              <Way title="From your code">
                <FromCode model={model} />
              </Way>
              <Way title="From an agent">
                <p className="mt-1 text-xs text-muted-foreground">With tide dev running, tide and your agents call this gateway: no key to copy.</p>
                <CopyBlock code={`tide -p "Hello"`} />
              </Way>
            </div>
            <div className="mt-6 flex items-center justify-center gap-2 text-xs text-muted-foreground" role="status">
              <span className="relative flex h-2 w-2">
                <span className="absolute inset-0 animate-ping rounded-full bg-primary opacity-60" />
                <span className="relative inline-flex h-2 w-2 rounded-full bg-primary" />
              </span>
              Waiting for the first call to <span className="font-mono text-foreground">{model}</span>
            </div>
          </>
        ) : (
          <div className="mx-auto mt-7 grid max-w-sm gap-6">
            <ul className="grid gap-2.5">
              <Line ok={providerCount > 0}>{providerCount > 0 ? "A provider is connected" : "No provider yet"}</Line>
              <Line ok={modelRows.length > 0}>{modelRows.length > 0 ? `${modelRows.length} model${modelRows.length > 1 ? "s" : ""} ready to call` : "No model yet"}</Line>
            </ul>
            <div className="flex flex-col items-center gap-3">
              <Button asChild className="gap-1.5">
                <Link to="/setup">Continue the setup <ArrowRight className="h-4 w-4" /></Link>
              </Button>
              {docs && (
                <a href={docs} target="_blank" rel="noreferrer" className="text-xs text-muted-foreground hover:text-foreground">
                  Read the get-started guide
                </a>
              )}
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
