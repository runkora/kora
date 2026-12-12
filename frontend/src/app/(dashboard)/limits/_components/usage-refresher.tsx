'use client';

/**
 * @tier 3 — limits-scoped. Re-renders the Limits route on an interval so the counts do not stay as
 * they were when the page opened. A hidden tab skips the refresh.
 */

import { useEffect } from 'react';
import { useRouter } from 'next/navigation';
import { USAGE_REFRESH_MS } from '../constants';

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
