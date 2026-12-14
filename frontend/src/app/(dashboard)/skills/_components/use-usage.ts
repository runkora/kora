'use client';

/** @tier 3 — Keep the current period visible while filtering or paging its run history. */
import { useEffect, useRef, useState } from 'react';
import type { Period } from '../../agents/_lib/spend';
import type { UsageLoader } from './usage-types';

export function useUsage<Query extends { query: string }, Data>(
  load: UsageLoader<Query, Data>,
  period: Period,
  filters: Query,
) {
  const [attempt, retry] = useState(0);
  const [response, setResponse] = useState<{
    load: UsageLoader<Query, Data>;
    period: Period;
    filters: Query;
    attempt: number;
    value: Data | number;
  }>();
  const lastQuery = useRef('');
  useEffect(() => {
    const controller = new AbortController();
    function request() {
      lastQuery.current = filters.query;
      void load(period, filters, controller.signal)
        .catch(() => 500)
        .then((value) => {
          if (!controller.signal.aborted) setResponse({ load, period, filters, attempt, value });
        });
    }
    // Only typing waits. A cleared search, paging or a new filter loads immediately.
    if (filters.query && filters.query !== lastQuery.current) {
      const timer = setTimeout(request, 300);
      return () => {
        clearTimeout(timer);
        controller.abort();
      };
    }
    request();
    return () => controller.abort();
  }, [load, period, filters, attempt]);
  const result =
    response?.load === load && response.period === period && response.attempt === attempt
      ? response.value
      : null;
  return {
    data: typeof result === 'number' ? null : result,
    status: typeof result === 'number' ? result : null,
    pending: response?.filters !== filters,
    retry: () => retry((n) => n + 1),
  };
}
