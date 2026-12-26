import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "@/lib/api/client";

export type SetupStatus = { finished: boolean; password_sign_in: boolean };
export type SetupState = { finished: boolean; skipped: boolean; has_account: boolean; database: { driver: string } };

export function fetchSetupStatus(): Promise<SetupStatus> {
  return api<SetupStatus>("/setup/status", { unauthenticated: true });
}

export function useSetupState() {
  return useQuery({
    queryKey: ["admin", "setup"],
    queryFn: () => api<SetupState>("/admin/setup"),
    staleTime: 60_000,
    retry: false,
  });
}

export function useCreateAccount() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: { username: string; password: string }) =>
      api<{ username: string }>("/admin/setup/account", { method: "POST", body }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["admin", "setup"] }),
  });
}

export function useFinishSetup() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (skipped: boolean) => api("/admin/setup/finish", { method: "POST", body: { skipped } }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["admin", "setup"] }),
  });
}

export function useReopenSetup() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api("/admin/setup/reopen", { method: "POST", body: {} }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["admin", "setup"] }),
  });
}

export function passwordSignIn(username: string, password: string): Promise<{ token: string }> {
  return api<{ token: string }>("/auth/password/login", { method: "POST", body: { username, password }, unauthenticated: true });
}

export const MIN_PASSWORD = 12;
