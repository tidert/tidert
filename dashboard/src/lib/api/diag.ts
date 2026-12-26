import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";


export type DiagCheck = { name: string; ok: boolean; detail: string };

export type DiagSystem = {
  now_utc: string;
  uptime_s: number;
  worker_pid: number;
  instance?: string;
  rss_mb: number | null;
  cpu_percent: number | null;
  goroutines?: number;
  go_version?: string;
  revision?: string;
  modified?: boolean;
  database?: string;
  db_ok?: boolean;
  db_latency_ms?: number;
  providers_count: number;
  models_count: number;
  credentials_count: number;
  routes_count: number;
  plans_count: number;
  checks?: DiagCheck[];
};

export function useDiagSystem(refetchMs = 10_000) {
  return useQuery({
    queryKey: ["diag", "system"],
    queryFn: () => api<DiagSystem>("/admin/diag/system"),
    refetchInterval: refetchMs,
  });
}


export type DiagRefreshResult = {
  ok: boolean;
  latency_ms: number;
  latency_ns?: number;
  plans_reloaded: number;
  cache: Partial<Record<"providers" | "credentials" | "models" | "routes" | "plans", number>>;
  failed?: Record<string, string>;
  instance?: string;
};

export function useDiagRefreshCache() {
  const qc = useQueryClient();
  return useMutation({
    onSuccess: () => qc.invalidateQueries({ queryKey: ["diag", "system"] }),
    mutationFn: () =>
      api<DiagRefreshResult>("/admin/diag/refresh-cache", { method: "POST" }),
  });
}


export type DiagCredTestResult = {
  ok: boolean;
  credential_id: string;
  provider?: string;
  latency_ms: number;
  latency_ns?: number;
  error?: string;
};

export function useDiagTestCredential() {
  return useMutation({
    mutationFn: (credId: string) =>
      api<DiagCredTestResult>(
        `/admin/diag/credentials/${encodeURIComponent(credId)}/test`,
        { method: "POST" },
      ),
  });
}


export type DiagRouteProbeResult = {
  ok: boolean;
  route_id: string;
  model_alias?: string;
  provider?: string;
  latency_ms: number;
  latency_ns?: number;
  error?: string;
};

export function useDiagProbeRoute() {
  return useMutation({
    mutationFn: (routeId: string) =>
      api<DiagRouteProbeResult>(
        `/admin/diag/routes/${encodeURIComponent(routeId)}/probe`,
        { method: "POST" },
      ),
  });
}


export type DiagRouteTestResult = {
  ok: boolean;
  route_id: string;
  model_alias?: string;
  credential_id?: string | null;
  provider?: string;
  real_model?: string;
  compat?: string;
  latency_ms: number;
  latency_ns?: number;
  http_status?: number;
  error_class?: string;
  error?: string;
  input_tokens?: number;
  output_tokens?: number;
  total_tokens?: number;
  response_preview?: string;
  finish_reason?: string;
};

export function useDiagTestRoute() {
  return useMutation({
    mutationFn: (routeId: string) =>
      api<DiagRouteTestResult>(
        `/admin/diag/routes/${encodeURIComponent(routeId)}/test`,
        { method: "POST" },
      ),
  });
}


export type DiagQuickChatRequest = {
  model?: string;
  route_id?: string;
  message: string;
  system?: string;
  max_tokens: number;
  temperature?: number;
};

export type DiagQuickChatResult = {
  ok: boolean;
  model_alias: string;
  provider?: string;
  real_model?: string;
  credential_id?: string | null;
  credential_label?: string | null;
  route_id?: string | null;
  input_tokens?: number;
  output_tokens?: number;
  cost_usd?: number;
  latency_ms: number;
  latency_ns?: number;
  response_preview?: string;
  error?: string;
  error_class?: string;
  upstream_status?: number;
  raw_response?: unknown;
};

export function useDiagQuickChat() {
  return useMutation({
    mutationFn: (body: DiagQuickChatRequest) =>
      api<DiagQuickChatResult>("/admin/diag/quick-chat", {
        method: "POST",
        body,
      }),
  });
}


export type DiagPreviewModelResult = {
  ok: boolean;
  provider?: string;
  real_model_id?: string;
  credential_label?: string;
  latency_ms: number;
  latency_ns?: number;
  response_preview?: string;
  error?: string;
  error_class?: string;
  error_hint?: string;
  upstream_status?: number;
  raw_request?: unknown;
  raw_response?: unknown;
};

/** Dry-run a (provider, real_model_id) combo BEFORE saving to the
 *  catalog. Reuses the provider's default credential. No persistence. */
export function useDiagPreviewModel() {
  return useMutation({
    mutationFn: (args: {
      provider_slug: string;
      real_model_id: string;
      is_custom?: boolean;
      message?: string;
    }) =>
      api<DiagPreviewModelResult>(
        `/admin/diag/providers/${encodeURIComponent(args.provider_slug)}/preview-model`,
        {
          method: "POST",
          body: {
            real_model_id: args.real_model_id,
            is_custom: args.is_custom ?? false,
            message: args.message ?? "Reply exactly OK",
          },
        },
      ),
  });
}

