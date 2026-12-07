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
import { useEffect, useRef, useState } from "react";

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
}

export interface LiveState {
  data: LiveSnapshot | null;
  connected: boolean;
  error: string | null;
}

/**
 * Subscribes for as long as the component is mounted.
 *
 * EventSource cannot carry an Authorization header, so this reads the stream
 * with fetch and parses the frames itself - the same reason the rest of the
 * dashboard cannot simply point an EventSource at the gateway.
 */
export function useLiveDispatch(): LiveState {
  const [data, setData] = useState<LiveSnapshot | null>(null);
  const [connected, setConnected] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const abortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    let stopped = false;
    let retry: ReturnType<typeof setTimeout> | undefined;

    const run = async () => {
      const ctrl = new AbortController();
      abortRef.current = ctrl;
      try {
        const token = getApiToken();
        const res = await fetch(`${getApiBaseUrl()}/admin/live`, {
          headers: {
            Accept: "text/event-stream",
            ...(token ? { Authorization: `Bearer ${token}` } : {}),
          },
          signal: ctrl.signal,
        });
        if (!res.ok || !res.body) {
          throw new Error(`stream HTTP ${res.status}`);
        }
        setConnected(true);
        setError(null);

        const reader = res.body.getReader();
        const decoder = new TextDecoder();
        let buffer = "";
        for (;;) {
          const { done, value } = await reader.read();
          if (done || stopped) break;
          buffer += decoder.decode(value, { stream: true });
          // Frames are separated by a blank line; keep the tail, which may be
          // half a frame.
          const frames = buffer.split("\n\n");
          buffer = frames.pop() ?? "";
          for (const frame of frames) {
            const line = frame.split("\n").find((l) => l.startsWith("data: "));
            if (!line) continue;
            try {
              setData(JSON.parse(line.slice(6)) as LiveSnapshot);
            } catch {
              /* A malformed frame is not worth dropping the stream. */
            }
          }
        }
      } catch (e) {
        if (stopped || (e as Error).name === "AbortError") return;
        setError((e as Error).message);
      } finally {
        setConnected(false);
      }
      // The gateway closes the connection after thirty minutes, and a network
      // blip should not leave the view frozen on stale numbers.
      if (!stopped) retry = setTimeout(run, 3000);
    };

    void run();
    return () => {
      stopped = true;
      if (retry) clearTimeout(retry);
      abortRef.current?.abort();
    };
  }, []);

  return { data, connected, error };
}
