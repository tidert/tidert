/**
 * TanStack hooks for the gateway's diagnostic surface
 * (``/admin/diag/*``).
 *
 * These tools probe the gateway WITHOUT touching the hot path of real
 * user requests: probes use the existing httpx pool with a 5s timeout,
 * quick-chat bypasses ``record()`` so it doesn't pollute usage stats.
 */

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, getApiBaseUrl, getApiToken, GatewayApiError } from "./client";

// ── System info ────────────────────────────────────────────────────

export type DiagSystem = {
  now_utc: string;
  uptime_s: number;
  worker_pid: number;
  rss_mb: number | null;
  cpu_percent: number | null;
  providers_count: number;
  models_count: number;
  credentials_count: number;
  routes_count: number;
  plans_count: number;
};

export function useDiagSystem(refetchMs = 10_000) {
  return useQuery({
    queryKey: ["diag", "system"],
    queryFn: () => api<DiagSystem>("/admin/diag/system"),
    refetchInterval: refetchMs,
  });
}

// ── Refresh cache ──────────────────────────────────────────────────

export type DiagRefreshResult = {
  ok: boolean;
  latency_ms: number;
  latency_ns?: number;
  plans_reloaded: number;
  cache: { providers: number; credentials: number; models: number; routes: number };
};

export function useDiagRefreshCache() {
  return useMutation({
    mutationFn: () =>
      api<DiagRefreshResult>("/admin/diag/refresh-cache", { method: "POST" }),
  });
}

// ── Credential test ────────────────────────────────────────────────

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

// ── Route probe ────────────────────────────────────────────────────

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

// ── Per-route end-to-end test (rich diagnostic) ────────────────────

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

// ── Quick chat ─────────────────────────────────────────────────────

export type DiagQuickChatRequest = {
  model: string;
  message?: string;
  max_tokens?: number;
  // New optional fields (backward-compat with existing callers)
  messages?: Array<{ role: string; content: string }>;
  temperature?: number;
  tools?: unknown[];
  // Pin to a specific route_id: skips priority resolution + disables failover
  route_id?: string;
};

export type DiagQuickChatResult = {
  ok: boolean;
  model_alias: string;
  provider?: string;
  real_model?: string;
  input_tokens?: number;
  output_tokens?: number;
  cost_usd?: number;
  latency_ms: number;
  latency_ns?: number;
  response_preview?: string;
  error?: string;
  // Trace + raw response (new in v2)
  served_by?: string;
  attempts?: number;
  route_id?: string | null;
  failover_trail?: string[];
  raw_response?: unknown;
  error_class?: string;
  error_hint?: string;
  upstream_status?: number;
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

// ── Quick transcribe (bypass quota + circuit breaker) ──────────────

export type DiagQuickTranscribeResult = {
  ok: boolean;
  model_alias: string;
  latency_ms: number;
  latency_ns?: number;
  text?: string;
  duration_seconds?: number;
  served_by?: string;
  attempts?: number;
  route_id?: string | null;
  failover_trail?: string[];
  raw_response?: unknown;
  error?: string;
  error_class?: string;
  error_hint?: string;
  upstream_status?: number;
};

/** One-shot audio transcription against the gateway's dispatch path.
 *  Bypasses quota recording and the route/credential circuit breaker
 *  (record_health=False), so an operator's probe never pollutes prod
 *  health stats. multipart/form-data body. */
export function useDiagQuickTranscribe() {
  return useMutation({
    mutationFn: async (args: {
      file: File;
      model: string;
      language?: string;
      prompt?: string;
      route_id?: string;
    }): Promise<DiagQuickTranscribeResult> => {
      const fd = new FormData();
      fd.append("file", args.file);
      fd.append("model", args.model);
      if (args.language) fd.append("language", args.language);
      if (args.prompt) fd.append("prompt", args.prompt);
      if (args.route_id) fd.append("route_id", args.route_id);
      const token = getApiToken();
      const res = await fetch(`${getApiBaseUrl()}/admin/diag/quick-transcribe`, {
        method: "POST",
        headers: token ? { Authorization: `Bearer ${token}` } : {},
        body: fd,
      });
      let json: unknown = null;
      try {
        json = await res.json();
      } catch {
        // non-JSON body (rare for our admin endpoints)
      }
      if (!res.ok) {
        throw new GatewayApiError(
          res.status,
          (json as { detail?: unknown } | null)?.detail ?? res.statusText,
        );
      }
      return json as DiagQuickTranscribeResult;
    },
  });
}

// ── Preview model (dry-run before add to catalog) ──────────────────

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

