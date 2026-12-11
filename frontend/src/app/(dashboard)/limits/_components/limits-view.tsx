'use client';

/**
 * @tier 3 — limits-scoped. Keeps the last usage that loaded. The route reloads every
 * USAGE_REFRESH_MS, and a reload that fails would otherwise replace the counts with an error. When
 * the failure is transient (a 5xx, a 408, a 429 or a network error) the page keeps showing the last good counts
 * and adds a note instead. A failure that is not transient, such as an expired session or lost
 * access, drops the kept counts and shows the error alert, so a signed-out or no-longer-authorised
 * user does not keep reading old counts. A first load that fails has no counts to keep and shows
 * the error alert.
 */

import { useState } from 'react';
import type { TenantConfiguredLimitsRaw, TenantLimitUsageRaw } from '@runkora/shared/api';
import { LimitsPage } from './limits-page';
import { UsageRefresher } from './usage-refresher';

export interface LimitsViewProps {
  usage: Record<string, TenantLimitUsageRaw> | null;
  configured: TenantConfiguredLimitsRaw;
  error: string | null;
  /** True when `error` is a failure that a later refresh can clear, so the last counts stay. */
  transient?: boolean;
}

interface LastGood {
  usage: Record<string, TenantLimitUsageRaw>;
  configured: TenantConfiguredLimitsRaw;
}

export function LimitsView({ usage, configured, error, transient = false }: LimitsViewProps) {
  const [lastGood, setLastGood] = useState<LastGood | null>(
    usage === null ? null : { usage, configured },
  );
  if (usage !== null && lastGood?.usage !== usage) setLastGood({ usage, configured });
  if (usage === null && !transient && lastGood !== null) setLastGood(null);

  const kept = usage === null && transient ? lastGood : null;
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
