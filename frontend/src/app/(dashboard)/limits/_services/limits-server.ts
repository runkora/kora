import 'server-only';

import { agentsClient } from '@runkora/server/agents-client';
import { loadFailure, type Loaded } from '@runkora/server/load-failure';
import type { TenantUsageResponse } from '@runkora/shared/api';

/**
 * Reads GET /api/v1/tenant/usage from kora-agents under the session token. kora-agents takes
 * the tenant from the token and refuses a caller without `platform:limits:read`.
 */
export async function loadTenantUsage(accessToken: string): Promise<Loaded<TenantUsageResponse>> {
  try {
    const body =
      await agentsClient(accessToken).get<Partial<TenantUsageResponse>>('/api/v1/tenant/usage');
    return { ok: true, data: { usage: body?.usage ?? {}, configured: body?.configured ?? {} } };
  } catch (err) {
    console.error('[loadTenantUsage] failed:', err);
    return loadFailure(err, 'the tenant limits');
  }
}
