/**
 * Infra-health probes for the gateway-go process.
 *
 * The gateway exposes three public health surfaces:
 *   GET /healthz   - process is up + DB reachable (cheap, no auth)
 *   GET /readyz    - process is up + ready to serve traffic (cheap, no auth)
 *   GET /admin/metrics  - Prometheus scrape; gated by admin JWT
 *
 * These hooks poll the first two endpoints every 5 s so the Overview
 * page can show a green/red infra tile that reflects gateway liveness
 * INDEPENDENTLY of the event-derived analytics (which lag by event
 * write latency and can falsely look idle when the DB write path is
 * stuck).
 */

import { useQuery } from "@tanstack/react-query";
import { getApiBaseUrl } from "./client";

export type HealthSnapshot = {
  ok: boolean;
  status: number;
  latency_ms: number;
  detail?: unknown;
};

async function probe(path: string): Promise<HealthSnapshot> {
  const started = performance.now();
  try {
    const resp = await fetch(`${getApiBaseUrl()}${path}`, {
      method: "GET",
      headers: { Accept: "application/json" },
    });
    const latency = Math.round(performance.now() - started);
    let detail: unknown = null;
    const text = await resp.text();
    if (text) {
      try { detail = JSON.parse(text); } catch { detail = text; }
    }
    return {
      ok: resp.ok,
      status: resp.status,
      latency_ms: latency,
      detail,
    };
  } catch (err) {
    const latency = Math.round(performance.now() - started);
    return {
      ok: false,
      status: 0,
      latency_ms: latency,
      detail: err instanceof Error ? err.message : String(err),
    };
  }
}

/** Liveness: process up + DB reachable. No auth. */
export function useHealthz() {
  return useQuery({
    queryKey: ["infra", "healthz"],
    queryFn: () => probe("/healthz"),
    refetchInterval: 5_000,
    refetchOnWindowFocus: false,
    retry: false,
  });
}

/** Readiness: process up + ready to serve. No auth. */
export function useReadyz() {
  return useQuery({
    queryKey: ["infra", "readyz"],
    queryFn: () => probe("/readyz"),
    refetchInterval: 5_000,
    refetchOnWindowFocus: false,
    retry: false,
  });
}
