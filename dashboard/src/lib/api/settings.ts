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
