/**
 * TanStack Query hooks for the gateway's writable config endpoints
 * (`/admin/{providers,credentials,models,routes}`).
 *
 * The gateway holds the live state in-memory and persists in Postgres
 * for restart durability; mutations write through both. After every
 * successful mutation we invalidate the relevant query so the UI
 * reflects the new state on the next render.
 */

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";

// ── Providers ────────────────────────────────────────────────────────

export type AuthFieldSpec = {
  name: string;
  label: string;
  kind: "secret" | "string" | "url" | "datetime";
  secret: boolean;
  required: boolean;
};

export type ProviderRow = {
  slug: string;
  name: string;
  base_url: string | null;
  compat: string;
  env_var: string | null;
  auth_type: string;
  auth_schema: AuthFieldSpec[];
  metadata: Record<string, unknown>;
  archived_at: string | null;
  created_at: string;
  updated_at: string;
  configured: boolean;
  credential_count: number;
};

export type ProviderInput = {
  slug: string;
  name: string;
  base_url?: string | null;
  compat?: string;
  env_var?: string | null;
  auth_type?: string;
  auth_schema?: AuthFieldSpec[];
  metadata?: Record<string, unknown>;
};

export type ProviderPatch = Partial<Omit<ProviderInput, "slug">>;

export function useProviders() {
  return useQuery({
    queryKey: ["admin", "providers"],
    queryFn: () =>
      api<{ count: number; rows: ProviderRow[] }>("/admin/providers"),
    refetchInterval: 60_000,
  });
}

export function useCreateProvider() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: ProviderInput) =>
      api<ProviderRow>("/admin/providers", { method: "POST", body }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["admin", "providers"] }),
  });
}

export function useUpdateProvider(slug: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: ProviderPatch) =>
      api<ProviderRow>(`/admin/providers/${encodeURIComponent(slug)}`, {
        method: "PATCH",
        body,
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["admin", "providers"] }),
  });
}

export function useDeleteProvider() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (slug: string) =>
      api<void>(`/admin/providers/${encodeURIComponent(slug)}`, {
        method: "DELETE",
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["admin", "providers"] });
      qc.invalidateQueries({ queryKey: ["admin", "credentials"] });
      qc.invalidateQueries({ queryKey: ["admin", "models"] });
      qc.invalidateQueries({ queryKey: ["admin", "routes"] });
    },
  });
}

// ── Upstream models (live introspection) ───────────────────────────

export type UpstreamModelRow = {
  id: string;
  display_name: string;
  owned_by: string;
  created: number | string | null;
};

export type UpstreamModelsResponse = {
  provider_slug: string;
  count?: number;
  rows: UpstreamModelRow[];
  /** Set when the gateway couldn't fetch (no_active_credential,
   *  bedrock_uses_sigv4, upstream_auth_failed_403, etc.). */
  reason?: string;
};

/** Fetch the live model catalogue exposed by the provider's API
 *  (e.g. ``GET https://api.openai.com/v1/models``). The gateway
 *  resolves the right credential + URL per compat dialect; the
 *  dashboard just renders the result.
 *
 *  ``enabled`` lets the caller defer the fetch until the user
 *  clicks "Show models" - useful on the Providers page where
 *  loading 25 catalogues at boot would burn quota and rate limits
 *  for nothing. Cached 5 min once fetched. */
export function useUpstreamModels(slug: string | null, enabled: boolean) {
  return useQuery({
    queryKey: ["admin", "upstream-models", slug],
    queryFn: () =>
      api<UpstreamModelsResponse>(
        `/admin/providers/${encodeURIComponent(slug ?? "")}/upstream-models`,
      ),
    enabled: Boolean(slug) && enabled,
    staleTime: 5 * 60_000,
    refetchOnWindowFocus: false,
    retry: false,
  });
}

// ── Credentials ──────────────────────────────────────────────────────

export type CredentialRow = {
  id: string;
  provider_slug: string;
  label: string;
  masked_value: string;
  masked_fields: Record<string, string>;
  status: "active" | "disabled";
  last_used_at: string | null;
  created_at: string;
  created_by: string | null;
  /** When true, the gateway keeps a warm SDK client for this credential
   * (saves the TCP+TLS handshake on every dispatch). */
  live_pool: boolean;
  /** Tier tag. Null/empty = uncategorised. Plans whitelist categories
   * via allowed_categories; the gateway picker filters routes by the
   * caller's plan before dispatching. */
  category: string | null;
};

export type CredentialCreateInput = {
  provider_slug: string;
  label: string;
  // Single-string back-compat shortcut for ``api_key`` providers.
  raw_value?: string;
  // Preferred shape: one entry per auth_schema field.
  secret_data?: Record<string, string>;
  /** Tier tag at create time. Optional; leave undefined to create
   * uncategorised. Existing credentials can be re-tagged via PATCH. */
  category?: string;
};

export function useCredentials(providerSlug?: string) {
  const params = providerSlug ? `?provider_slug=${encodeURIComponent(providerSlug)}` : "";
  return useQuery({
    queryKey: ["admin", "credentials", providerSlug ?? "all"],
    queryFn: () =>
      api<{ count: number; rows: CredentialRow[] }>(`/admin/credentials${params}`),
    refetchInterval: 60_000,
  });
}

export function useCreateCredential() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: CredentialCreateInput) =>
      api<CredentialRow>("/admin/credentials", { method: "POST", body }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["admin", "credentials"] });
      qc.invalidateQueries({ queryKey: ["admin", "providers"] });
    },
  });
}

export function useRotateCredential() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, raw_value, secret_data }: {
      id: string;
      raw_value?: string;
      secret_data?: Record<string, string>;
    }) =>
      api<CredentialRow>(`/admin/credentials/${id}/rotate`, {
        method: "POST",
        body: { raw_value, secret_data },
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["admin", "credentials"] }),
  });
}

export function usePatchCredential() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, label, status, category }: {
      id: string;
      label?: string;
      status?: "active" | "disabled";
      /** Pass an empty string to clear the category (uncategorise).
       *  Pass a slug to re-tag. Leave undefined to keep the existing value. */
      category?: string;
    }) =>
      api<CredentialRow>(`/admin/credentials/${id}`, {
        method: "PATCH",
        body: { label, status, category },
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["admin", "credentials"] });
      qc.invalidateQueries({ queryKey: ["plans"] });
    },
  });
}

/** Multi-account routing health, per credential. This surface exposes
 *  the live dispatcher state: in-flight requests right now, consecutive
 *  429s, whether the credential is in 429 cooldown and how many seconds
 *  left, and the lifetime dispatched count. Refreshed every 5s. */
export type CredentialHealth = {
  cred_id: string;
  label: string | null;
  provider_slug: string | null;
  status: string | null;
  inflight: number;
  consecutive_429s: number;
  is_429_blocked: boolean;
  blocked_for_s: number;
  total_dispatched: number;
};

export function useCredentialsHealth() {
  return useQuery({
    queryKey: ["admin", "credentials", "health"],
    queryFn: () =>
      api<{ count: number; rows: CredentialHealth[] }>(
        "/admin/credentials/health",
      ),
    refetchInterval: 5_000,
  });
}

export function useDeleteCredential() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      api<void>(`/admin/credentials/${id}`, { method: "DELETE" }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["admin", "credentials"] });
      qc.invalidateQueries({ queryKey: ["admin", "providers"] });
    },
  });
}

// ── Models ───────────────────────────────────────────────────────────

/** Modality tag — drives the public `/v1/models.kind` field and lets
 *  the dashboard group models by surface (chat tab, audio tab, …). */
export type ModelKind =
  | "chat"
  | "audio"
  | "image"
  | "video"
  | "realtime"
  | "embedding";

export const MODEL_KIND_OPTIONS: { value: ModelKind; label: string; help: string }[] = [
  { value: "chat", label: "Chat (LLM)", help: "POST /v1/chat/completions — text-to-text" },
  { value: "audio", label: "Audio", help: "TTS / STT / translations — /v1/audio/*" },
  { value: "image", label: "Image", help: "Image generation + edits — /v1/images/*" },
  { value: "video", label: "Video", help: "Video generation — /v1/videos/*" },
  { value: "realtime", label: "Realtime", help: "Duplex voice WS — /v1/realtime" },
  { value: "embedding", label: "Embedding", help: "Vector embeddings — /v1/embeddings (planned)" },
];

export type ModelRow = {
  alias: string;
  provider_slug: string;
  real_model_id: string;
  kind: ModelKind;
  cost_per_1k_input_tokens: number;
  cost_per_1k_output_tokens: number;
  cost_per_1k_cache_read_tokens: number;
  cost_per_1k_cache_write_tokens: number;
  /** Per-minute price for audio aliases (whisper-*). Default 0 (chat-only models). */
  cost_per_minute_audio: number;
  /** Multiplies the price billed for this model. 1.0 = the cost itself. */
  token_multiplier: number;
  /** Where a call's cost comes from: the provider's reported cost when
   *  there is one ("auto"), or always this model's prices ("price_list"). */
  pricing_source: PricingSource;
  /** Margin in percent on top of the cost; null uses the gateway default. */
  markup_percent: number | null;
  price_tiers: PriceTier[];
  cost_per_web_search: number;
  cost_per_image: number;
  max_context_tokens: number | null;
  /** Per-request output ceiling. 0 / null = unknown, no cap surfaced. */
  max_output_tokens: number | null;
  is_custom: boolean;
  /** Short human blurb shown in model pickers. */
  description: string;
  /** Whether the model can produce reasoning at all. */
  supports_reasoning: boolean;
  /** How a client asks for reasoning: none | effort | budget | builtin. */
  reasoning_type: ReasoningType;
  /** For reasoning_type='effort', the allowed levels (e.g. ["low","medium","high"]). */
  reasoning_levels: string[];
  metadata: Record<string, unknown>;
  archived_at: string | null;
  created_at: string;
  updated_at: string;
};

export type ReasoningType = "none" | "effort" | "budget" | "builtin";

export type PricingSource = "auto" | "price_list";

/** Prices for a whole request once its input passes above_input_tokens.
 *  A price left at 0 keeps the model's own. */
export type PriceTier = {
  above_input_tokens: number;
  cost_per_1k_input_tokens?: number;
  cost_per_1k_output_tokens?: number;
  cost_per_1k_cache_read_tokens?: number;
  cost_per_1k_cache_write_tokens?: number;
};

export type ModelInput = {
  alias: string;
  provider_slug: string;
  real_model_id: string;
  kind?: ModelKind;
  cost_per_1k_input_tokens?: number;
  cost_per_1k_output_tokens?: number;
  cost_per_1k_cache_read_tokens?: number;
  cost_per_1k_cache_write_tokens?: number;
  cost_per_minute_audio?: number;
  token_multiplier?: number;
  pricing_source?: PricingSource;
  markup_percent?: number | null;
  price_tiers?: PriceTier[];
  cost_per_web_search?: number;
  cost_per_image?: number;
  max_context_tokens?: number | null;
  max_output_tokens?: number | null;
  is_custom?: boolean;
  description?: string;
  supports_reasoning?: boolean;
  reasoning_type?: ReasoningType;
  reasoning_levels?: string[];
  metadata?: Record<string, unknown>;
};

export type ModelPatch = Partial<Omit<ModelInput, "alias">>;

export function useModels() {
  return useQuery({
    queryKey: ["admin", "models"],
    queryFn: () => api<{ count: number; rows: ModelRow[] }>("/admin/models"),
    refetchInterval: 60_000,
  });
}

export function useCreateModel() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: ModelInput) =>
      api<ModelRow>("/admin/models", { method: "POST", body }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["admin", "models"] }),
  });
}

export function useUpdateModel(alias: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: ModelPatch) =>
      api<ModelRow>(`/admin/models/${encodeURIComponent(alias)}`, {
        method: "PATCH",
        body,
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["admin", "models"] }),
  });
}

// Archive a model (soft): DELETE now sets archived_at server-side, so the model
// vanishes from the client catalog while its billing history is preserved.
export function useArchiveModel() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (alias: string) =>
      api<void>(`/admin/models/${encodeURIComponent(alias)}`, {
        method: "DELETE",
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["admin", "models"] });
      qc.invalidateQueries({ queryKey: ["admin", "routes"] });
    },
  });
}

// Restore an archived model (clears archived_at).
export function useUnarchiveModel() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (alias: string) =>
      api<void>(`/admin/models/${encodeURIComponent(alias)}/unarchive`, {
        method: "POST",
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["admin", "models"] });
      qc.invalidateQueries({ queryKey: ["admin", "routes"] });
    },
  });
}

// Hard-delete a model. The server refuses (409 model_in_use) if the model has
// any consumption history — those can only be archived.
export function useHardDeleteModel() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (alias: string) =>
      api<void>(`/admin/models/${encodeURIComponent(alias)}/hard`, {
        method: "DELETE",
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["admin", "models"] });
      qc.invalidateQueries({ queryKey: ["admin", "routes"] });
    },
  });
}

// Back-compat alias — old name mapped to the soft archive.
export const useDeleteModel = useArchiveModel;

// ── Routes ───────────────────────────────────────────────────────────

export type RouteRow = {
  id: string;
  model_alias: string;
  credential_id: string;
  priority: number;
  updated_at: string;
  // Cross-provider routing: each route owns its dispatch identity.
  // ``credential_provider_slug`` is the provider the credential lives
  // under (must equal ``provider_slug`` post-API-validation).
  provider_slug: string;
  real_model_id: string;
  compat: string;
  base_url: string | null;
  dispatch_headers: Record<string, string>;
  credential_label: string | null;
  credential_provider_slug: string | null;
  is_blocked: boolean;
  consecutive_failures: number;
  last_error: string;
};

export type RouteIdentityFields = {
  provider_slug?: string;
  real_model_id?: string;
  compat?: string;
  base_url?: string | null;
  dispatch_headers?: Record<string, string>;
};

export function useRoutes() {
  return useQuery({
    queryKey: ["admin", "routes"],
    queryFn: () => api<{ count: number; rows: RouteRow[] }>("/admin/routes"),
    // Health is the primary thing we want to react to - poll faster
    // here so the dashboard reflects failover within seconds.
    refetchInterval: 5_000,
  });
}

export function useCreateRoute() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      model_alias: string;
      credential_id: string;
      priority: number;
    } & RouteIdentityFields) =>
      api<RouteRow>("/admin/routes", { method: "POST", body }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["admin", "routes"] }),
  });
}

export function usePatchRoute() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, ...body }: {
      id: string;
      credential_id?: string;
      priority?: number;
    } & RouteIdentityFields) =>
      api<RouteRow>(`/admin/routes/${id}`, {
        method: "PATCH",
        body,
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["admin", "routes"] }),
  });
}

/** Force a credential's block state to clear, ahead of the cooldown.
 *  Block state is per-credential, so unblocking one route effectively
 *  unblocks every route that shares the same credential. Used by the
 *  "Unblock now" button on the Routing page. */
export function useUnblockRoute() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      api<RouteRow>(`/admin/routes/${id}/unblock`, { method: "POST" }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["admin", "routes"] });
      qc.invalidateQueries({ queryKey: ["admin", "credentials", "health"] });
    },
  });
}

export function usePromoteRoute() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, shift_existing = true }: {
      id: string;
      shift_existing?: boolean;
    }) =>
      api<RouteRow>(`/admin/routes/${id}/promote`, {
        method: "POST",
        body: { shift_existing },
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["admin", "routes"] }),
  });
}

export function useDeleteRoute() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      api<void>(`/admin/routes/${id}`, { method: "DELETE" }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["admin", "routes"] }),
  });
}

// ── Models grouped by category (derived view) ────────────────────────

export type ModelInCategory = {
  alias: string;
  provider_slug: string;
  real_model_id: string;
  cost_per_1k_input_tokens: number;
  cost_per_1k_output_tokens: number;
  max_context_tokens: number;
  route_count: number;
  /** Other category slugs this model also appears under. Lets the UI
   *  show "also in: pro" badges next to the alias. */
  also_in_categories: string[];
};

export type CategoryModelsSection = {
  slug: string;
  name: string;
  description: string;
  display_order: number;
  models: ModelInCategory[];
};

export type ModelsByCategoryResponse = {
  categories: CategoryModelsSection[];
  uncategorized: ModelInCategory[];
};

export function useModelsByCategory() {
  return useQuery({
    queryKey: ["admin", "models-by-category"],
    queryFn: () => api<ModelsByCategoryResponse>("/admin/models-by-category"),
    refetchInterval: 30_000,
  });
}

export type WireCategoryRequest = {
  category: string;
  provider_slug: string;
  alias: string;
  real_model_id: string;
  cost_per_1k_input_tokens?: number;
  cost_per_1k_output_tokens?: number;
  cost_per_1k_cache_read_tokens?: number;
  cost_per_1k_cache_write_tokens?: number;
  max_context_tokens?: number;
  token_multiplier?: number;
  dry_run?: boolean;
};

export type WireCategoryPlanEntry = {
  credential_id: string;
  credential_label: string;
  priority: number;
  will_create: boolean;
};

export type WireCategoryResponse = {
  dry_run: boolean;
  category: string;
  model_created: boolean;
  model_existed: boolean;
  routes_created: number;
  routes_existed: number;
  plan: WireCategoryPlanEntry[];
};

/** Atomic helper: creates the model row if absent, then wires routes
 *  from this alias to every active credential in (provider, category).
 *  Idempotent: re-runs with the same (alias, provider, category) just
 *  add new credentials that landed since last time, never duplicates.
 *  Set `dry_run: true` to get the plan without writing. */
export function useWireModelToCategory() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: WireCategoryRequest) =>
      api<WireCategoryResponse>("/admin/models/wire-category", { method: "POST", body }),
    onSuccess: (data) => {
      // dry_run = no writes; don't invalidate.
      if (data?.dry_run) return;
      qc.invalidateQueries({ queryKey: ["admin", "models"] });
      qc.invalidateQueries({ queryKey: ["admin", "models-by-category"] });
      qc.invalidateQueries({ queryKey: ["admin", "routes"] });
    },
  });
}

// ── OAuth login (device flow) ────────────────────────────────────────

export type DeviceFlowStart = {
  state: string;
  user_code: string;
  verification_uri: string;
  expires_in: number;
  interval: number;
  status: string;
};

export type DeviceFlowStatus = DeviceFlowStart & {
  status: "pending" | "connected" | "expired" | "error";
  credential_id: string | null;
  error: string | null;
};

export async function startCopilotDeviceFlow(opts: {
  label?: string;
  target_provider_slug?: string;
}): Promise<DeviceFlowStart> {
  return api<DeviceFlowStart>("/admin/oauth/copilot/start", {
    method: "POST",
    body: {
      label: opts.label || "Default",
      target_provider_slug: opts.target_provider_slug || "github_copilot",
    },
  });
}

export async function startOAuth2DeviceFlow(opts: {
  label: string;
  provider_slug: string;
  device_code_url: string;
  token_endpoint: string;
  client_id: string;
  scope?: string;
}): Promise<DeviceFlowStart> {
  return api<DeviceFlowStart>("/admin/oauth/oauth2/start", {
    method: "POST",
    body: { ...opts, scope: opts.scope || "" },
  });
}

export async function pollDeviceFlow(state: string): Promise<DeviceFlowStatus> {
  return api<DeviceFlowStatus>(
    `/admin/oauth/status/${encodeURIComponent(state)}`,
  );
}

export async function forgetDeviceFlow(state: string): Promise<void> {
  await api<void>(`/admin/oauth/forget/${encodeURIComponent(state)}`, {
    method: "POST",
  });
}

/** Force-refresh an OAuth credential's access_token immediately,
 *  regardless of expiry. Hits the same code path as the background
 *  refresher but without the 10-minute safety window. The dashboard
 *  surfaces this on every OAuth-backed credential (claude_code,
 *  github_copilot, google, notion, slack, discord). */
export function useRefreshOAuthCredential() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (credId: string) =>
      api<{ ok: boolean; cred_id: string }>(
        `/admin/oauth/refresh/${encodeURIComponent(credId)}`,
        { method: "POST" },
      ),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["admin", "credentials"] });
      qc.invalidateQueries({ queryKey: ["admin", "credentials", "health"] });
    },
  });
}
