import type { TenantConfiguredLimitsRaw, TenantLimitUsageRaw } from '@runkora/shared/api';

const UPDATED_AT = '2026-12-07T10:15:00Z';

const entry = (used: number, limit: number, level: number): TenantLimitUsageRaw => ({
  used,
  limit,
  level,
  updatedAt: UPDATED_AT,
});

/** One limit at each level, as GET /api/v1/tenant/usage returns them. */
export const MOCK_USAGE: Record<string, TenantLimitUsageRaw> = {
  agents: entry(8, 10, 80),
  triggers: entry(3, 20, 0),
  roles: entry(5, 10, 50),
  concurrent_runs: entry(4, 4, 100),
  concurrent_sandboxes: entry(1, 6, 0),
};

/** The request rate and the sandbox size cap, as GET /api/v1/tenant/usage returns them. */
export const MOCK_CONFIGURED: TenantConfiguredLimitsRaw = {
  requestsPerMinute: 600,
  sandboxSize: { cpu: '2', memory: '4Gi' },
};
