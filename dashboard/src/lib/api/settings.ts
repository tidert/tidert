/**
 * TanStack hooks for the gateway runtime settings surface
 * (``/admin/settings/*``).
 *
 * Phase A is read-only: we display every operator-tunable flag and
 * its current value. Toggling still requires an env var change +
 * gateway restart. Phase B will add a PUT endpoint that mutates the
 * live ``Settings`` singleton without restart.
 */

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";

export type RuntimeFlag = {
  key: string;
  group: string;
  kind: "bool" | "int" | "float" | "str";
  label: string;
  description: string;
  value: boolean | number | string | null;
  editable: boolean;
  min?: number;
  max?: number;
  restart_required?: boolean;
  restart_reason?: string;
  /** When false, the gateway-go runtime currently ignores this flag.
   *  Toggling persists to the DB but no code path reads it back at
   *  request time. The dashboard renders a "(not wired)" badge and
   *  disables the input to spare operators from silent no-ops. */
  implemented?: boolean;
};

export type SensitiveFlag = {
  key: string;
  group: string;
  label: string;
  description: string;
  configured: boolean;
  preview: string;
};

export type RuntimeSettings = {
  flags: RuntimeFlag[];
  sensitive: SensitiveFlag[];
  live_override_enabled: boolean;
};

export function useRuntimeSettings(refetchMs = 30_000) {
  return useQuery({
    queryKey: ["settings", "runtime"],
    queryFn: () => api<RuntimeSettings>("/admin/settings/runtime"),
    refetchInterval: refetchMs,
  });
}

export type RuntimeSettingUpdate = {
  key: string;
  value: boolean | number | string | null;
};

/**
 * Phase B: persist a flag override. Server-side this writes to the
 * ``gateway_runtime_settings`` table AND mutates the live Settings
 * singleton so the dispatch path picks it up on the next request.
 *
 * In phase A this hook still exists but the endpoint returns 501 if
 * the operator tries to call it; the UI hides the save button while
 * ``live_override_enabled=false``.
 */
export function useUpdateRuntimeSetting() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: RuntimeSettingUpdate) =>
      api<{ ok: boolean; key: string; value: unknown }>(
        "/admin/settings/runtime",
        { method: "PUT", body },
      ),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["settings", "runtime"] });
    },
  });
}
