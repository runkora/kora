import 'server-only';

import { config } from '@runkora/server/config';
import { ApiError } from '@runkora/server/api-error';
import { loadFailure, type Loaded } from '@runkora/server/load-failure';
import type { TenantUsageResponse } from '@runkora/shared/api';

const UPSTREAM_TIMEOUT_MS = 10_000;

/**
 * Reads GET /api/v1/tenant/usage from kora-agents under the session token. kora-agents takes
 * the tenant from the token and refuses a caller without `platform:limits:read`.
 */
export async function loadTenantUsage(accessToken: string): Promise<Loaded<TenantUsageResponse>> {
  try {
    const response = await fetch(`${config.koraAgentsUrl}/api/v1/tenant/usage`, {
      headers: { Accept: 'application/json', Authorization: `Bearer ${accessToken}` },
      cache: 'no-store',
      signal: AbortSignal.timeout(UPSTREAM_TIMEOUT_MS),
    });
    if (!response.ok) {
      const err = (await response.json().catch(() => ({}))) as { code?: string; message?: string };
      throw new ApiError(
        response.status,
        err.code ?? 'UNKNOWN',
        err.message ?? response.statusText,
      );
    }
    const body = (await response.json()) as Partial<TenantUsageResponse>;
    return { ok: true, data: { usage: body.usage ?? {} } };
  } catch (err) {
    console.error('[loadTenantUsage] failed:', err);
    return loadFailure(err, 'the tenant limits');
  }
}
