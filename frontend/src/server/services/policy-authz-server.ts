import 'server-only';

import { config } from '@runkora/server/config';
import type { ScopesExplainResponse } from '@runkora/shared/api';

// ── Result types ─────────────────────────────────────────────────────────────

type Ok<T> = { ok: true; data: T };
type Err = { ok: false; status: number; message: string };
type Result<T> = Ok<T> | Err;

// ── Internal fetch helper ────────────────────────────────────────────────────

export async function policyAuthzFetch<T>(
  path: string,
  accessToken: string,
  init?: RequestInit,
): Promise<Result<T>> {
  let res: Response;
  try {
    res = await fetch(`${config.policyGatewayUrl}/policy${path}`, {
      ...init,
      headers: {
        Authorization: `Bearer ${accessToken}`,
        'Content-Type': 'application/json',
        ...init?.headers,
      },
      cache: 'no-store',
      signal: AbortSignal.timeout(10_000),
    });
  } catch (err) {
    const isTimeout = err instanceof DOMException && err.name === 'TimeoutError';
    console.error(`[policyAuthzFetch] ${path}: ${isTimeout ? 'timeout' : 'network error'}`, err);
    return {
      ok: false,
      status: isTimeout ? 504 : 502,
      message: isTimeout
        ? 'Policy authorization API timed out'
        : 'Failed to reach policy authorization API',
    };
  }

  if (!res.ok) {
    const body = await res.text().catch(() => '');
    console.error(`[policyAuthzFetch] ${path}: ${res.status} ${res.statusText}`);
    return { ok: false, status: res.status, message: body || res.statusText };
  }

  try {
    const data = (await res.json()) as T;
    return { ok: true, data };
  } catch {
    console.error(`[policyAuthzFetch] ${path}: failed to parse JSON`);
    return { ok: false, status: 502, message: 'Invalid response from policy authorization API' };
  }
}

// ── Policy authorization (PDP) endpoints ───────────────────────────────────────────

export async function fetchScopesExplain(
  accessToken: string,
  principalType?: string,
  principalId?: string,
): Promise<Result<ScopesExplainResponse>> {
  const params = new URLSearchParams();
  if (principalType) params.set('principal_type', principalType);
  if (principalId) params.set('principal_id', principalId);
  const qs = params.toString();
  const result = await policyAuthzFetch<ScopesExplainResponse>(
    `/scopes/explain${qs ? `?${qs}` : ''}`,
    accessToken,
  );

  if (!result.ok) return result;
  // The policy service returns null slices before the first bundle is available.
  const data = result.data;
  return {
    ok: true,
    data: {
      ...data,
      from_roles: data.from_roles ?? [],
      from_grants: data.from_grants ?? [],
      effective_scopes: data.effective_scopes ?? [],
    },
  };
}
