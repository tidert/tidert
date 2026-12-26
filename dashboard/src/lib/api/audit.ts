import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { api } from "./client";
import { spanKey, spanQuery, type Span } from "@/lib/period";

export type AuditEntry = {
  id: number;
  at: string;
  actor_id: string;
  actor_email: string;
  actor_kind: string;
  method: string;
  route: string;
  path: string;
  target_kind: string;
  target_id: string;
  fields: string[];
  status: number;
  duration_ns: number;
  ip: string;
  user_agent: string;
  instance_id: string;
};

export type AuditPage = { entries: AuditEntry[]; next_cursor?: string };

export type AuditCount = { value: string; label: string; n: number };

export type AuditSummary = { actors: AuditCount[]; targets: AuditCount[]; total: number; failed: number };

export type AuditFilter = { actor?: string; targetKind?: string; q?: string; failed?: boolean; cursor?: string };

export function useAuditLog(span: Span, f: AuditFilter, limit = 50) {
  return useQuery({
    queryKey: ["audit", "log", spanKey(span), f.actor ?? "", f.targetKind ?? "", f.q ?? "", !!f.failed, f.cursor ?? "", limit],
    queryFn: () => {
      const qs = new URLSearchParams({ limit: String(limit) });
      if (f.actor) qs.set("actor", f.actor);
      if (f.targetKind) qs.set("target_kind", f.targetKind);
      if (f.q) qs.set("q", f.q);
      if (f.failed) qs.set("failed", "1");
      if (f.cursor) qs.set("cursor", f.cursor);
      return api<AuditPage>(`/admin/audit/log?${qs.toString()}&${spanQuery(span)}`);
    },
    placeholderData: keepPreviousData,
    refetchInterval: 30_000,
  });
}

export function useAuditSummary(span: Span) {
  return useQuery({
    queryKey: ["audit", "summary", spanKey(span)],
    queryFn: () => api<AuditSummary>(`/admin/audit/summary?${spanQuery(span)}`),
    refetchInterval: 30_000,
  });
}
