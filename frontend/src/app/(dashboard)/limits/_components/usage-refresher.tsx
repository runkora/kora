'use client';

/**
 * @tier 3 — limits-scoped. Re-renders the Limits route on an interval so the counts do not stay as
 * they were when the page opened. A hidden tab skips the refresh.
 */

import { useEffect } from 'react';
import { useRouter } from 'next/navigation';

/** How often the route reloads its usage. The backend reporter writes about every 15 seconds. */
export const USAGE_REFRESH_MS = 30_000;

export function UsageRefresher({ intervalMs = USAGE_REFRESH_MS }: { intervalMs?: number }) {
  const router = useRouter();
  useEffect(() => {
    const id = setInterval(() => {
      if (document.visibilityState === 'visible') router.refresh();
    }, intervalMs);
    return () => clearInterval(id);
  }, [router, intervalMs]);
  return null;
}
