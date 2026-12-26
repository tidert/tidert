/**
 * Live dispatch state, pushed by the gateway over SSE.
 *
 * The "Currently running" table this replaces was not live and not free: it
 * asked Postgres, every three seconds and once per viewer, to group the last
 * five minutes of usage events, then stamped every row "active". A finished
 * agent kept showing as running for five minutes, and a single-event run
 * reported an elapsed time of zero.
 *
 * These numbers come from counters the gateway already keeps in memory - one
 * atomic add per dispatch - so subscribing costs no query and no extra work on
 * the request path.
 */
import { useSyncExternalStore } from "react";

import { getApiBaseUrl, getApiToken } from "./client";

export interface LiveRow {
  cred_id: string;
  inflight: number;
  total_dispatched: number;
  consecutive_429s: number;
  blocked: boolean;
  blocked_for_s: number;
}

export interface LiveSnapshot {
  instance: string;
  observed_at: string;
  inflight: number;
  blocked_count: number;
  credentials: number;
  rows: LiveRow[];
  view?: LiveView;
}

export interface LiveViewSession {
  session_id: string;
  user_id: string;
  app_id: string;
  model: string;
  calls: number;
  agents: number;
  tokens: number;
  cost_usd: number;
  errors: number;
  first_call_at: string;
  last_call_at: string;
  running: number;
  running_since?: string;
}

export interface LiveView {
  instances: number;
  stats: {
    window_seconds: number;
    requests: number;
    rps: number;
    errors: number;
    tokens_total: number;
    cost_usd: number;
    cache_hits: number;
    failover_requests: number;
    avg_latency_ms: number | null;
    p50_latency_ms: number | null;
    p95_latency_ms: number | null;
    p99_latency_ms: number | null;
    last_event_at: string | null;
    running_calls: number;
  };
  working: { window_seconds: number; total: number; exact: boolean; sessions: LiveViewSession[] };
}

export interface LiveState {
  data: LiveSnapshot | null;
  connected: boolean;
  error: string | null;
  receivedAt: number | null;
}

type Listener = () => void;

const stream = {
  state: { data: null, connected: false, error: null, receivedAt: null } as LiveState,
  listeners: new Set<Listener>(),
  stop: null as null | (() => void),
};

function set(next: Partial<LiveState>) {
  stream.state = { ...stream.state, ...next };
  for (const l of stream.listeners) l();
}

function open(): () => void {
  let stopped = false;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let ctrl: AbortController | null = null;
  const run = async () => {
    ctrl = new AbortController();
    try {
      const token = getApiToken();
      const res = await fetch(`${getApiBaseUrl()}/admin/live`, {
        headers: { Accept: "text/event-stream", ...(token ? { Authorization: `Bearer ${token}` } : {}) },
        signal: ctrl.signal,
      });
      if (!res.ok || !res.body) throw new Error(`stream HTTP ${res.status}`);
      set({ connected: true, error: null });
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buffer = "";
      for (;;) {
        const { done, value } = await reader.read();
        if (done || stopped) break;
        buffer += decoder.decode(value, { stream: true });
        const frames = buffer.split("\n\n");
        buffer = frames.pop() ?? "";
        for (const frame of frames) {
          const line = frame.split("\n").find((l) => l.startsWith("data: "));
          if (!line) continue;
          try {
            set({ data: JSON.parse(line.slice(6)) as LiveSnapshot, receivedAt: Date.now() });
          } catch {
            continue;
          }
        }
      }
    } catch (e) {
      if (stopped || (e as Error).name === "AbortError") return;
      set({ error: (e as Error).message });
    } finally {
      if (!stopped) set({ connected: false });
    }
    if (!stopped) retry = setTimeout(run, 3000);
  };
  void run();
  return () => {
    stopped = true;
    if (retry) clearTimeout(retry);
    ctrl?.abort();
    stream.state = { data: null, connected: false, error: null, receivedAt: null };
  };
}

function subscribe(l: Listener): () => void {
  stream.listeners.add(l);
  if (!stream.stop) stream.stop = open();
  return () => {
    stream.listeners.delete(l);
    if (stream.listeners.size === 0 && stream.stop) {
      stream.stop();
      stream.stop = null;
    }
  };
}

export function useLiveDispatch(): LiveState {
  return useSyncExternalStore(subscribe, () => stream.state);
}
