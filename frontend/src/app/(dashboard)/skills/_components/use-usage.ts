'use client';

/** @tier 3 — Keep the current period visible while filtering or paging its run history. */
import { useEffect, useState } from 'react';
import type { Period } from '../../agents/_lib/spend';
import type { UsageLoader } from './usage-types';

export function useUsage<Query, Data>(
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
  useEffect(() => {
    const controller = new AbortController();
    void load(period, filters, controller.signal)
      .catch(() => 500)
      .then((value) => {
        if (!controller.signal.aborted) setResponse({ load, period, filters, attempt, value });
      });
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
