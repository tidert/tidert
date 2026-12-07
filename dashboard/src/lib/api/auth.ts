/**
 * The users the gateway has seen. Accounts themselves live at the
 * developer's identity provider; the gateway keeps each user's id with the
 * email and name their tokens carried (/admin/users).
 */
import { useQuery } from "@tanstack/react-query";
import { api, GatewayApiError } from "./client";

export type AdminUser = {
  id: string;
  email: string | null;
  display_name: string | null;
  first_seen_at: string;
  last_seen_at: string;
  plan_id: string | null;
  wallet_usd: number;
};

export type AdminUserList = {
  users: AdminUser[];
  total: number;
  limit: number;
  offset: number;
  has_more: boolean;
};

export type UserListFilters = {
  q?: string;
  limit?: number;
  offset?: number;
};

type Row = {
  user_id: string;
  email: string | null;
  name: string | null;
  first_seen_at: string;
  last_seen_at: string;
  plan_id: string | null;
  wallet_usd: number;
};

function toUser(r: Row): AdminUser {
  return {
    id: r.user_id,
    email: r.email,
    display_name: r.name,
    first_seen_at: r.first_seen_at,
    last_seen_at: r.last_seen_at,
    plan_id: r.plan_id,
    wallet_usd: r.wallet_usd,
  };
}

async function listUsers(f: UserListFilters): Promise<AdminUserList> {
  const sp = new URLSearchParams();
  if (f.q) sp.set("q", f.q);
  if (f.limit !== undefined) sp.set("limit", String(f.limit));
  if (f.offset !== undefined) sp.set("offset", String(f.offset));
  const qs = sp.toString();
  const r = await api<Omit<AdminUserList, "users"> & { users: Row[] }>(`/admin/users${qs ? `?${qs}` : ""}`);
  return { ...r, users: r.users.map(toUser) };
}

export function useAdminUsers(filters: UserListFilters = {}) {
  return useQuery({
    queryKey: ["users", "list", filters],
    queryFn: () => listUsers(filters),
    refetchInterval: 60_000,
  });
}

/** One user; null when the gateway has not seen them yet (they may still
 *  have a plan or a wallet assigned in advance). */
export function useAdminUser(userId: string | null) {
  return useQuery({
    queryKey: ["users", "one", userId],
    enabled: !!userId,
    queryFn: async () => {
      try {
        return toUser(await api<Row>(`/admin/users/${encodeURIComponent(userId!)}`));
      } catch (e) {
        if (e instanceof GatewayApiError && e.status === 404) return null;
        throw e;
      }
    },
  });
}

/**
 * The most recently seen users, as a Map<user_id, AdminUser>, so tables
 * can show an email next to an id. Users beyond it show their id.
 */
export function useUserDirectory() {
  return useQuery({
    queryKey: ["users", "directory"],
    queryFn: async () => {
      const map = new Map<string, AdminUser>();
      const LIMIT = 500;
      for (let page = 0; page < 2; page++) {
        const r = await listUsers({ limit: LIMIT, offset: page * LIMIT });
        for (const u of r.users) map.set(u.id, u);
        if (!r.has_more) break;
      }
      return map;
    },
    staleTime: 5 * 60_000,
    refetchOnMount: false,
    refetchOnWindowFocus: false,
  });
}
