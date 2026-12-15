export function usd(v: number): string {
  if (v >= 100) return `$${v.toFixed(0)}`;
  if (v >= 1) return `$${v.toFixed(2)}`;
  return `$${v.toFixed(4)}`;
}

export function count(v: number): string {
  if (v >= 1_000_000) return `${(v / 1_000_000).toFixed(1)}M`;
  if (v >= 10_000) return `${(v / 1000).toFixed(0)}k`;
  if (v >= 1000) return `${(v / 1000).toFixed(1)}k`;
  return String(Math.round(v));
}

/**
 * A token total split as the gateway counts it: what the models read (the cached part included, read or written) and
 * what they wrote. Input and output add up to tokens_total.
 */
export function tokenParts(t: { tokens_input?: number; tokens_output?: number; cache_read_tokens?: number; gateway_counted_requests?: number }): string | undefined {
  if (t.tokens_input === undefined) return undefined;
  const cached = t.cache_read_tokens ? ` (${count(t.cache_read_tokens)} from cache)` : "";
  const byGateway = t.gateway_counted_requests ? ` · ${count(t.gateway_counted_requests)} ${t.gateway_counted_requests === 1 ? "request" : "requests"} counted by the gateway: the provider sent no usage` : "";
  return `${count(t.tokens_input)} in${cached} · ${count(t.tokens_output ?? 0)} out${byGateway}`;
}
