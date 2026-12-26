/**
 * Thin fetch wrapper used by every TanStack Query hook in this app.
 *
 *   1. Resolve the gateway base URL from config.json (gateway_url), else
 *      VITE_GATEWAY_URL, else the dashboard's own origin.
 *   2. Send the signed-in credential as Authorization: Bearer <token>.
 *   3. Surface non-2xx responses as typed `GatewayApiError` with the
 *      structured detail body the gateway returns (code/reason/etc.).
 *   4. A 401 signs out: the credential expired or was revoked.
 *
 * The credential lives in sessionStorage: it leaves with the tab.
 */
import { appConfig } from "@/lib/appConfig";

const TOKEN_KEY = "gateway_token";

export const SIGNED_OUT_EVENT = "gateway:signed-out";

export class GatewayApiError extends Error {
  status: number;
  detail: unknown;
  constructor(status: number, detail: unknown, message?: string) {
    super(message || `gateway_${status}`);
    this.status = status;
    this.detail = detail;
    this.name = "GatewayApiError";
  }
}

export function getApiBaseUrl(): string {
  const url =
    appConfig().gateway_url ||
    import.meta.env.VITE_GATEWAY_URL ||
    (typeof window !== "undefined" ? window.location.origin : "");
  return url.replace(/\/$/, "");
}

export function getApiToken(): string | null {
  try {
    return sessionStorage.getItem(TOKEN_KEY);
  } catch {
    return null;
  }
}

export function setApiToken(token: string | null): void {
  try {
    if (token) sessionStorage.setItem(TOKEN_KEY, token);
    else sessionStorage.removeItem(TOKEN_KEY);
  } catch {
    // Storage disabled: the next request gets a 401 and the sign-in shows.
  }
}

/** Forgets the credential and tells the app to show the sign-in. */
export function signOut(): void {
  const token = getApiToken();
  if (token?.startsWith("tide-session-") && typeof fetch === "function") {
    void fetch(`${getApiBaseUrl()}/auth/password/logout`, { method: "POST", headers: { Authorization: `Bearer ${token}` } }).catch(() => undefined);
  }
  setApiToken(null);
  if (typeof window !== "undefined") window.dispatchEvent(new Event(SIGNED_OUT_EVENT));
}

interface RequestOptions {
  method?: "GET" | "POST" | "PUT" | "DELETE" | "PATCH";
  body?: unknown;
  signal?: AbortSignal;
  // Skip the auth header for unauthenticated public endpoints (none
  // today, but kept for parity with the gateway's /healthz).
  unauthenticated?: boolean;
}

function messageFromErrorBody(
  detail: unknown,
  payload: unknown,
  status: number,
): string {
  if (typeof detail === "string" && detail) return detail;
  if (detail && typeof detail === "object") {
    const d = detail as Record<string, unknown>;
    for (const key of ["message", "reason", "code"]) {
      if (typeof d[key] === "string" && d[key]) return d[key] as string;
    }
  }
  if (payload && typeof payload === "object" && "error" in payload) {
    const e = (payload as { error: unknown }).error;
    if (e && typeof e === "object" && typeof (e as Record<string, unknown>).message === "string") {
      return (e as Record<string, unknown>).message as string;
    }
  }
  return `gateway_${status}`;
}

async function callJson<T>(
  baseUrl: string,
  path: string,
  opts: RequestOptions,
): Promise<T> {
  const { method = "GET", body, signal, unauthenticated } = opts;
  const headers: Record<string, string> = { Accept: "application/json" };
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
  }
  if (!unauthenticated) {
    const token = getApiToken();
    if (!token) {
      throw new GatewayApiError(0, null, "missing_jwt");
    }
    headers.Authorization = `Bearer ${token}`;
  }
  const resp = await fetch(`${baseUrl}${path}`, {
    method,
    headers,
    body: body !== undefined ? JSON.stringify(body) : undefined,
    signal,
  });
  if (resp.status === 204) return undefined as T;
  let payload: unknown = null;
  const text = await resp.text();
  if (text) {
    try { payload = JSON.parse(text); } catch { payload = text; }
  }
  if (resp.status === 401 && !unauthenticated) {
    signOut();
  }
  if (!resp.ok) {
    const detail =
      payload && typeof payload === "object" && "detail" in payload
        ? (payload as { detail: unknown }).detail
        : payload;
    throw new GatewayApiError(
      resp.status,
      detail,
      messageFromErrorBody(detail, payload, resp.status),
    );
  }
  return payload as T;
}

export async function api<T = unknown>(
  path: string,
  opts: RequestOptions = {},
): Promise<T> {
  return callJson<T>(getApiBaseUrl(), path, opts);
}
