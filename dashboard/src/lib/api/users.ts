/**
 * TanStack Query hooks for /admin/quota/users/* and /v1/quota/me.
 *
 * The gateway has no `list all users` endpoint by design: user rows
 * are owned by the central auth service. The dashboard's Users page
 * works against a list of user_ids it discovers via the
 * /admin/usage/top-users endpoint - that's the most relevant set
 * (= users who actually consumed something) for an admin view.
 */

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";
import type {
  MyQuota,
  UserPlanAssignInput,
  UserQuotaView,
} from "./types";

export function useMyQuota() {
  return useQuery({
    queryKey: ["my-quota"],
    queryFn: () => api<MyQuota>("/v1/quota/me"),
    refetchInterval: 30_000,
  });
}

export function useUserQuota(userId: string | null | undefined) {
  return useQuery({
    queryKey: ["users", userId],
    queryFn: () =>
      api<UserQuotaView>(
        `/admin/quota/users/${encodeURIComponent(userId as string)}`,
      ),
    enabled: !!userId,
    // Live view: refresh counters, sticky block and the overage wallet balance
    // every 5s while the tab is focused, so an operator watching a user sees
    // the wallet drain (and the block clear) as the agent works. Not in the
    // background — no polling when the tab isn't active.
    refetchInterval: 5000,
    refetchIntervalInBackground: false,
  });
}

export function useAssignUserPlan(userId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: UserPlanAssignInput) =>
      api(`/admin/quota/users/${encodeURIComponent(userId)}`, {
        method: "PUT",
        body,
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["users", userId] });
    },
  });
}

export function useResetUserQuota() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (userId: string) =>
      api(`/admin/quota/users/${encodeURIComponent(userId)}`, {
        method: "DELETE",
      }),
    onSuccess: (_, userId) => {
      qc.invalidateQueries({ queryKey: ["users", userId] });
      qc.invalidateQueries({ queryKey: ["usage"] });
    },
  });
}

// ── Per-user overage (extra usage on top of plan limit) ───────────

/**
 * Shape of the ``extra_usage_def`` payload. Maps metric → window →
 * { limit, reset }. The supervisor adds these amounts to the plan
 * limit before deciding whether to set a sticky block.
 */
export type ExtraUsageRule = {
  limit: number;
  reset?: "fixed_daily" | "fixed_weekly" | "fixed_monthly" | "rolling_from_first" | "fixed";
};
export type ExtraUsageMetric = {
  per_minute?: ExtraUsageRule;
  per_hour?: ExtraUsageRule;
  per_day?: ExtraUsageRule;
  per_week?: ExtraUsageRule;
  per_month?: ExtraUsageRule;
};
export type ExtraUsageDef = {
  tokens_total?: ExtraUsageMetric;
  tokens_input?: ExtraUsageMetric;
  tokens_output?: ExtraUsageMetric;
  requests?: ExtraUsageMetric;
  messages?: ExtraUsageMetric;
  cost_usd?: ExtraUsageMetric;
};

export function useSetUserOverage(userId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (extra_usage_def: ExtraUsageDef | null) =>
      api(`/admin/quota/users/${encodeURIComponent(userId)}/overage`, {
        method: "PUT",
        body: { extra_usage_def },
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["users", userId] });
    },
  });
}

export function useClearUserOverage() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (userId: string) =>
      api(`/admin/quota/users/${encodeURIComponent(userId)}/overage`, {
        method: "DELETE",
      }),
    onSuccess: (_, userId) => {
      qc.invalidateQueries({ queryKey: ["users", userId] });
    },
  });
}

// ── USD overage WALLET (cash on top of the plan) ───────────────────
// Cash consumed AFTER the plan limit (day/week/cycle — whichever binds
// first), drained by real request cost, persisting across cycles until
// spent. Crediting it also lifts the user's sticky block immediately.
export function useCreditUserWallet(userId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: { amount_usd: number; mode?: "add" | "set"; reason?: string }) =>
      api<{ user_id: string; balance_usd: number }>(
        `/admin/quota/users/${encodeURIComponent(userId)}/wallet`,
        { method: "POST", body: { mode: "add", ...input } },
      ),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["users", userId] });
      qc.invalidateQueries({ queryKey: ["usage"] });
    },
  });
}
