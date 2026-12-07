/**
 * TanStack Query hooks for the /admin/quota/plans endpoints.
 *
 * Cache strategy: every mutation invalidates the `plans` list query so
 * the table re-fetches without a manual refresh. Plan deletes/updates
 * also invalidate any user-detail queries because the resolved
 * effective_limits depends on the plan.
 */

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";
import type { Plan, PlanCreateInput, PlanUpdateInput } from "./types";

const KEY = ["plans"] as const;

export function usePlans() {
  return useQuery({
    queryKey: KEY,
    queryFn: async () => {
      const resp = await api<{ data: Plan[] }>("/admin/quota/plans");
      return resp.data;
    },
  });
}

export function useCreatePlan() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: PlanCreateInput) =>
      api<Plan>("/admin/quota/plans", { method: "POST", body }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: KEY });
      qc.invalidateQueries({ queryKey: ["users"] });
    },
  });
}

export function useUpdatePlan(planId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: PlanUpdateInput) =>
      api<Plan>(`/admin/quota/plans/${encodeURIComponent(planId)}`, {
        method: "PUT",
        body,
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: KEY });
      qc.invalidateQueries({ queryKey: ["plans", planId] });
      qc.invalidateQueries({ queryKey: ["users"] });
    },
  });
}

export function useDeletePlan() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (planId: string) =>
      api<{ deleted: boolean; plan_id: string }>(
        `/admin/quota/plans/${encodeURIComponent(planId)}`,
        { method: "DELETE" },
      ),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: KEY });
      qc.invalidateQueries({ queryKey: ["users"] });
    },
  });
}
