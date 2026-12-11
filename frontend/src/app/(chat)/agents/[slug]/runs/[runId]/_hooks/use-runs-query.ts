'use client';

import { useSearchParams } from 'next/navigation';

/**
 * The Runs page's filters when the run was opened from it, undefined otherwise. Only `from=runs`
 * counts, and the back link's path is fixed, so the URL cannot send the reader elsewhere.
 */
export function useRunsQuery(): string | undefined {
  const params = useSearchParams();
  return params?.get('from') === 'runs'
    ? new URLSearchParams(params.get('runs') ?? '').toString()
    : undefined;
}
