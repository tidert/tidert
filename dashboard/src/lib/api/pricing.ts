import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";
import type { PriceTier } from "./config";

export type PriceStatus = "ok" | "missing_price" | "differs" | "incomplete" | "not_found";

export type CatalogPrice = {
  cost_per_1k_input_tokens: number;
  cost_per_1k_output_tokens: number;
  cost_per_1k_cache_read_tokens: number;
  cost_per_1k_cache_write_tokens: number;
  price_tiers: PriceTier[] | null;
  cost_per_web_search: number;
  max_context_tokens: number;
  source: string;
  key: string;
};

export type ModelPriceCheck = {
  model: {
    alias: string;
    provider_slug: string;
    real_model_id: string;
    kind: string;
    pricing_source: string;
  };
  status: PriceStatus;
  catalog?: CatalogPrice;
  diffs: { field: string; current: number; catalog: number }[];
};

export type CatalogSource = {
  name: string;
  format: string;
  url: string;
  ok: boolean;
  error?: string;
  models: number;
  fetched_at: string;
};

export type PriceReport = {
  checked_at: string;
  drift_percent: number;
  sources: CatalogSource[];
  counts: Partial<Record<PriceStatus, number>>;
  models: ModelPriceCheck[];
};

export type PriceAlerts = {
  enabled: boolean;
  report: { checked_at: string; counts: Partial<Record<PriceStatus, number>>; sources: CatalogSource[] } | null;
  alerts: ModelPriceCheck[];
};

export function usePriceAlerts() {
  return useQuery({
    queryKey: ["pricing", "alerts"],
    queryFn: () => api<PriceAlerts>("/admin/pricing/alerts"),
    refetchInterval: 5 * 60_000,
  });
}

export function usePriceCheck(enabled: boolean) {
  return useQuery({
    queryKey: ["pricing", "check"],
    queryFn: () => api<PriceReport>("/admin/pricing/check"),
    enabled,
    staleTime: 60_000,
  });
}

export function useRefreshPriceCheck() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<PriceReport>("/admin/pricing/check?refresh=1"),
    onSuccess: (r) => {
      qc.setQueryData(["pricing", "check"], r);
      qc.invalidateQueries({ queryKey: ["pricing", "alerts"] });
    },
  });
}

export function useImportPrices() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (aliases: string[]) =>
      api<{ imported: { alias: string }[]; skipped: { alias: string; reason: string }[] }>("/admin/pricing/import", {
        method: "POST",
        body: { aliases },
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["admin", "models"] });
      qc.invalidateQueries({ queryKey: ["pricing"] });
    },
  });
}

export type AddProviderModelsResult = {
  added: { alias: string; routes: number; priced: boolean; reason?: string; local?: boolean }[];
  skipped: { model: string; reason: string }[];
};

export function useAddProviderModels() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ slug, models }: { slug: string; models: string[] }) =>
      api<AddProviderModelsResult>(`/admin/providers/${encodeURIComponent(slug)}/models`, { method: "POST", body: { models } }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["admin", "models"] });
      qc.invalidateQueries({ queryKey: ["admin", "routes"] });
      qc.invalidateQueries({ queryKey: ["pricing"] });
    },
  });
}
