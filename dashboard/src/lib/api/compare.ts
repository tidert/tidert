import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { api } from "./client";
import { spanKey, spanQuery, type Span } from "@/lib/period";

export type CompareRow = {
  alias: string;
  provider: string | null;
  real_model_id: string | null;
  found: boolean;
  priced: boolean;
  is_source: boolean;
  cost_usd: number | null;
  chat_cost_usd: number | null;
  audio_cost_usd: number | null;
  delta_usd: number | null;
  delta_pct: number | null;
  cost_per_request_usd: number | null;
  token_multiplier: number;
  has_price_tiers: boolean;
  observed: { requests: number; avg_latency_ms: number | null; error_rate: number | null } | null;
};

export type CompareProvider = {
  model: string;
  provider: string;
  requests: number;
  share: number;
  errors: number;
  error_rate: number;
  handed_off: number;
  p50_latency_ms: number | null;
  p95_latency_ms: number | null;
  first_token_calls: number;
  first_token_p50_ms: number | null;
  first_token_p95_ms: number | null;
  output_tokens_per_second: number | null;
};

export type CompareResult = {
  source: string;
  days: number;
  from: string;
  until: string;
  user_id: string | null;
  app_id: string | null;
  volume: {
    requests: number;
    cache_hits: number;
    transcriptions: number;
    prompt_tokens: number;
    completion_tokens: number;
    non_cached_input_tokens: number;
    cache_read_tokens: number;
    cache_write_tokens: number;
    audio_seconds: number;
    audio_minutes: number;
    requests_above_a_price_tier: number;
    billed_cost_usd: number;
    first_call_at: string | null;
    last_call_at: string | null;
    users: number;
    apps: number;
    errors: number;
  };
  actual_cost_usd: number;
  source_list_cost_usd: number | null;
  candidates: CompareRow[];
  providers: CompareProvider[];
};

export function useCompare(opts: { source: string; candidates: string[]; span: Span; userId?: string; appId?: string }) {
  const { source, candidates, span, userId, appId } = opts;
  return useQuery({
    queryKey: ["usage", "compare", source, candidates.join(","), spanKey(span), userId ?? "", appId ?? ""],
    queryFn: () => {
      const qs = new URLSearchParams({ source, candidates: candidates.join(",") });
      if (userId) qs.set("user_id", userId);
      if (appId) qs.set("app_id", appId);
      return api<CompareResult>(`/admin/usage/compare-aliases?${qs.toString()}&${spanQuery(span)}`);
    },
    enabled: !!source && candidates.length > 0,
    staleTime: 60_000,
    placeholderData: keepPreviousData,
  });
}
