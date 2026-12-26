import { useQuery } from "@tanstack/react-query";
import { api } from "./client";

export type CatalogGroup = "lab" | "inference" | "aggregator" | "cloud" | "local";

export type CatalogProvider = {
  slug: string;
  name: string;
  group: CatalogGroup;
  compat: string;
  base_url: string;
  env_var: string;
  keys_url: string;
  docs_url: string;
  auth: "api_key" | "none";
  added: boolean;
  params?: string[];
  proven?: { date: string; model: string; features: string[] };
};

export const FEATURE_LABELS: Record<string, string> = {
  chat: "Chat",
  stream: "Streaming",
  tools: "Tools",
  vision: "Images",
  cache_read: "Cache read",
  cache_write: "Cache write",
};

export function useProviderCatalog(enabled = true) {
  return useQuery({
    queryKey: ["admin", "providers", "catalog"],
    queryFn: () => api<{ providers: CatalogProvider[] }>("/admin/providers/catalog"),
    enabled,
    staleTime: 30_000,
  });
}
