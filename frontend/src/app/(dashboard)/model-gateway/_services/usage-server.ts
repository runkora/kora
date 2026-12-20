import 'server-only';

import { config } from '@runkora/server/config';
import type { InferenceUsageRecord, ListUsageResponse } from '../_types';

// ── Usage stats ───────────────────────────────────────────────────────────────

export interface TokenUsageStat {
  token_id: string;
  request_count: number;
  last_used: string; // RFC3339
}

export type UsageStatsResult =
  { ok: true; stats: TokenUsageStat[] } | { ok: false; status: number; message: string };

export async function fetchUsageStats(accessToken: string): Promise<UsageStatsResult> {
  const url = `${config.inferenceGatewayUrl}/usage/stats`;
  let res: Response;
  try {
    res = await fetch(url, {
      headers: { Authorization: `Bearer ${accessToken}` },
      cache: 'no-store',
      signal: AbortSignal.timeout(10_000),
    });
  } catch (err) {
    const isTimeout = err instanceof DOMException && err.name === 'TimeoutError';
    return {
      ok: false,
      status: isTimeout ? 504 : 502,
      message: isTimeout ? 'Inference gateway timed out' : 'Failed to reach inference gateway',
    };
  }

  if (!res.ok) {
    const body = await res.text().catch(() => '');
    return { ok: false, status: res.status, message: body || res.statusText };
  }

  try {
    const body = (await res.json()) as { data: TokenUsageStat[] };
    return { ok: true, stats: body.data ?? [] };
  } catch {
    return { ok: false, status: 502, message: 'Invalid response from inference gateway' };
  }
}

// These aggregates describe inference only. Skip them for the unfiltered list
// and on subsequent pages, where the browser already has the summary.
export async function fetchKeyUsage(accessToken: string, key?: string) {
  if (!key) return null;
  const result = await fetchUsageStats(accessToken);
  if (!result.ok) {
    console.warn('[fetchKeyUsage] Inference usage summary unavailable', { status: result.status });
    return null;
  }
  return result.stats.find((stat) => stat.token_id === key) ?? null;
}

// ── ListUsageParams ───────────────────────────────────────────────────────────

export interface ListUsageParams {
  tokenId?: string;
  provider?: string;
  apiDialect?: string;
  status?: string;
  from?: string;
  to?: string;
  limit?: number;
  cursor?: string;
}

// ── Result types ──────────────────────────────────────────────────────────────

export type ListUsageResult =
  | {
      ok: true;
      records: InferenceUsageRecord[];
      hasNextPage: boolean;
      nextCursor: string | null;
      limit: number;
    }
  | { ok: false; status: number; message: string };

// ── fetchUsageFromGateway ─────────────────────────────────────────────────────
//
// Server-only utility. Calls GET /v1/usage on the inference gateway with the
// authenticated user's access token. TenantID and PrincipalID are always
// enforced server-side from the JWT — they cannot be overridden here.
//
// Never call this from client-side code.

export async function fetchUsageFromGateway(
  accessToken: string,
  params: ListUsageParams = {},
): Promise<ListUsageResult> {
  const qs = new URLSearchParams();
  if (params.tokenId) qs.set('token_id', params.tokenId);
  if (params.provider) qs.set('provider', params.provider);
  if (params.apiDialect) qs.set('api_dialect', params.apiDialect);
  if (params.status) qs.set('status', params.status);
  if (params.from) qs.set('from', params.from);
  if (params.to) qs.set('to', params.to);
  if (params.limit !== undefined) qs.set('limit', String(params.limit));
  if (params.cursor) qs.set('cursor', params.cursor);

  const url = `${config.inferenceGatewayUrl}/usage${qs.size > 0 ? `?${qs.toString()}` : ''}`;

  let res: Response;
  try {
    res = await fetch(url, {
      headers: { Authorization: `Bearer ${accessToken}` },
      cache: 'no-store',
      signal: AbortSignal.timeout(10_000),
    });
  } catch (err) {
    const isTimeout = err instanceof DOMException && err.name === 'TimeoutError';
    console.error(`[fetchUsageFromGateway] ${isTimeout ? 'timeout' : 'network error'}:`, err);
    return {
      ok: false,
      status: isTimeout ? 504 : 502,
      message: isTimeout ? 'Inference gateway timed out' : 'Failed to reach inference gateway',
    };
  }

  if (!res.ok) {
    const body = await res.text().catch(() => '');
    console.error(`[fetchUsageFromGateway] gateway responded ${res.status} ${res.statusText}`);
    return { ok: false, status: res.status, message: body || res.statusText };
  }

  let body: ListUsageResponse;
  try {
    body = (await res.json()) as ListUsageResponse;
  } catch {
    console.error('[fetchUsageFromGateway] failed to parse gateway response as JSON');
    return { ok: false, status: 502, message: 'Invalid response from inference gateway' };
  }

  return {
    ok: true,
    records: body.data ?? [],
    hasNextPage: body.has_next_page,
    nextCursor: body.next_cursor,
    limit: body.limit,
  };
}
