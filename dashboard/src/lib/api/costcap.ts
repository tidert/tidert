/**
 * Hooks for the global org-wide spend ceiling. The gateway enforces
 * a hard 402 on every chat call once the running total reaches the
 * cap, so the cap is a billing-tier kill-switch. The dashboard reads
 * the current state every 10 s and exposes write endpoints to raise,
 * lower, or disable it without a daemon restart.
 */

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";

export type CostCapState = {
  /** Configured ceiling in USD. 0 = enforcement off. */
  cap_usd: number;
  /** Running total since the current period began. */
  spent_usd: number;
  /** spent_usd / cap_usd × 100, capped at 100. 0 when disabled. */
  used_percent: number;
  period: "daily" | "monthly";
  /** ISO timestamp of the current period's start (UTC). */
  period_start: string;
  /** True when cap_usd > 0. */
  enforcement_on: boolean;
  /** True when the NEXT chat call would be 402'd by the gateway. */
  would_block_next: boolean;
};

const KEY = ["admin", "cost-cap"] as const;

export function useCostCap() {
  return useQuery({
    queryKey: KEY,
    queryFn: () => api<CostCapState>("/admin/cost-cap"),
    refetchInterval: 10_000,
  });
}

export function useUpdateCostCap() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: { cap_usd: number; period: "daily" | "monthly" }) =>
      api<CostCapState>("/admin/cost-cap", { method: "PUT", body }),
    onSuccess: () => qc.invalidateQueries({ queryKey: KEY }),
  });
}

export function useDisableCostCap() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<CostCapState>("/admin/cost-cap", { method: "DELETE" }),
    onSuccess: () => qc.invalidateQueries({ queryKey: KEY }),
  });
}
