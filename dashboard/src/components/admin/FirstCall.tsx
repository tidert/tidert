import { Activity, HeartPulse, Rocket, TrendingUp, Wallet } from "lucide-react";
import { GetStarted, CopyBlock } from "@/components/admin/GetStarted";
import { useProviders, useCredentials, useModels } from "@/lib/api/config";
import { useAdminApiKeys } from "@/lib/api/apiKeys";
import { getApiBaseUrl } from "@/lib/api/client";

export function FirstCall() {
  const providers = useProviders();
  const credentials = useCredentials();
  const models = useModels();
  const keys = useAdminApiKeys();
  const alias = models.data?.rows[0]?.alias ?? "default";
  const base = getApiBaseUrl();
  const steps = [
    {
      title: "Add a provider",
      body: "The API your models come from: OpenAI, Anthropic, Mistral, a local Ollama, an aggregator.",
      done: (providers.data?.count ?? 0) > 0,
      to: "/providers",
      cta: "New provider",
    },
    {
      title: "Add its key",
      body: "It is encrypted with the gateway's master key before it is stored.",
      done: (credentials.data?.count ?? 0) > 0,
      to: "/credentials",
      cta: "Add credential",
    },
    {
      title: "Add a model",
      body: "The alias is the name your clients send; the real model id is what the provider receives.",
      done: (models.data?.count ?? 0) > 0,
      to: "/models",
      cta: "New model",
    },
    {
      title: "Create an API key",
      body: "The sk-tide-… token is shown once: keep it in TIDE_KEY for the next step.",
      done: (keys.data?.length ?? 0) > 0,
      to: "/api-keys",
      cta: "New key",
    },
    {
      title: "Make a call",
      body: "Any OpenAI SDK works the same way, with this gateway's /v1 as its base URL.",
    },
  ];
  const ready = steps.slice(0, 4).every((s) => s.done);
  return (
    <GetStarted
      icon={Rocket}
      title="Send your first call"
      description="Spend, users and traces show up here once a call has gone through the gateway. Five steps get you there."
      steps={steps}
      features={[
        { icon: Wallet, title: "Spend, requests and tokens", text: "Summed over the period, with how much was read from the provider's cache." },
        { icon: Activity, title: "Live", text: "Calls in flight, calls per minute, spend and latency over the last 60 seconds." },
        { icon: TrendingUp, title: "Anomalies", text: "Users whose spend yesterday was far from their usual level." },
        { icon: HeartPulse, title: "Health", text: "The gateway's own services and the state of each provider key." },
      ]}
      docs="get-started"
    >
      {ready && (
        <CopyBlock
          code={`curl ${base}/v1/chat/completions \\
  -H "Authorization: Bearer $TIDE_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{"model": "${alias}", "messages": [{"role": "user", "content": "Hello"}]}'`}
        />
      )}
    </GetStarted>
  );
}
