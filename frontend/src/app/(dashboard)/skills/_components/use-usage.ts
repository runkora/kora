'use client';

/** @tier 3 — Keep the current period visible while filtering or paging its run history. */
import { useEffect, useRef, useState } from 'react';
import type { Period } from '../../agents/_lib/spend';
import type { UsageLoader } from '../_types/usage';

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
    data: Data | null;
    status: number | null;
  }>();
  const lastQuery = useRef('');
  useEffect(() => {
    const controller = new AbortController();
    function request() {
      lastQuery.current = filters.query;
      void load(period, filters, controller.signal)
        .catch(() => 500)
        .then((value) => {
          if (controller.signal.aborted) return;
          setResponse((previous) => {
            const request = { load, period, filters, attempt };
            if (typeof value !== 'number') return { ...request, data: value, status: null };
            // Only the period summary is reusable. Never retain it after loss of access.
            const retain =
              value !== 401 &&
              value !== 403 &&
              previous?.load === load &&
              previous.period === period;
            return { ...request, data: retain ? previous.data : null, status: value };
          });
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
  const current = response?.load === load && response.period === period ? response : undefined;
  const pending = current?.filters !== filters || current?.attempt !== attempt;
  return {
    data: current?.data ?? null,
    status: pending ? null : current.status,
    pending,
    retry: () => retry((n) => n + 1),
  };
}
