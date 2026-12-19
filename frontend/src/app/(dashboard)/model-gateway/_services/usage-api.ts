// ── Usage API service ─────────────────────────────────────────────────────────
//
// Client-side fetch helper. Calls the BFF route handler at /api/usage — never
// the Go backend directly (which is server-only via koraClient).

import { ApiRoute } from '@runkora/lib/routing/api-routes';
import type { InferenceUsageRecord } from '../_types';
import type { TokenUsageStat } from './usage-server';
import type { PAT } from '@runkora/shared/api';

export interface FetchUsageResult {
  records: InferenceUsageRecord[];
  hasNextPage: boolean;
  nextCursor: string | null;
  pats: PAT[];
  keyUsage?: TokenUsageStat | null;
  error: string | null;
}

/**
 * Fetch usage records from the BFF proxy route.
 *
 * Pass an optional `key` (PAT UUID) to filter by a specific API key and an
 * optional `cursor` for cursor-based pagination.
 *
 * Returns a normalised result object — never throws — so callers can
 * pattern-match on `error` without a try/catch at every call site.
 */
export async function fetchUsage(params?: {
  key?: string;
  cursor?: string;
}): Promise<FetchUsageResult> {
  const empty = { records: [], hasNextPage: false, nextCursor: null, pats: [] };

  let res: Response;
  try {
    res = await fetch(ApiRoute.usage.GET(params), { cache: 'no-store' });
  } catch {
    return { ...empty, error: 'Network error: could not reach the server.' };
  }

  if (!res.ok) {
    let message = `Request failed (${res.status})`;
    try {
      const body = (await res.json()) as { message?: string };
      if (body.message) message = body.message;
    } catch {
      // ignore parse errors; keep the status-code message
    }
    return { ...empty, error: message };
  }

  const data = (await res.json()) as {
    records: InferenceUsageRecord[];
    hasNextPage: boolean;
    nextCursor: string | null;
    pats: PAT[];
    keyUsage?: TokenUsageStat | null;
  };
  return {
    records: data.records ?? [],
    hasNextPage: data.hasNextPage ?? false,
    nextCursor: data.nextCursor ?? null,
    pats: data.pats ?? [],
    keyUsage: data.keyUsage,
    error: null,
  };
}
