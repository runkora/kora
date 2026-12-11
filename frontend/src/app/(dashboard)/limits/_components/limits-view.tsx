'use client';

/**
 * @tier 3 — limits-scoped. Keeps the last usage that loaded. The route reloads every
 * USAGE_REFRESH_MS, and a reload that fails would otherwise replace the counts with an error. The
 * page keeps showing the last good counts and adds a note instead. A first load that fails has no
 * counts to keep and shows the error alert.
 */

import { useState } from 'react';
import type { TenantConfiguredLimitsRaw, TenantLimitUsageRaw } from '@runkora/shared/api';
import { LimitsPage } from './limits-page';
import { UsageRefresher } from './usage-refresher';

export interface LimitsViewProps {
  usage: Record<string, TenantLimitUsageRaw> | null;
  configured: TenantConfiguredLimitsRaw;
  error: string | null;
}

interface LastGood {
  usage: Record<string, TenantLimitUsageRaw>;
  configured: TenantConfiguredLimitsRaw;
}

export function LimitsView({ usage, configured, error }: LimitsViewProps) {
  const [lastGood, setLastGood] = useState<LastGood | null>(
    usage === null ? null : { usage, configured },
  );
  if (usage !== null && lastGood?.usage !== usage) setLastGood({ usage, configured });

  const kept = usage === null ? lastGood : null;
  return (
    <>
      <UsageRefresher />
      <LimitsPage
        usage={usage ?? kept?.usage ?? null}
        configured={usage === null ? (kept?.configured ?? {}) : configured}
        error={kept === null ? error : null}
        refreshError={kept === null ? null : error}
      />
    </>
  );
}
