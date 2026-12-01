'use client';

/**
 * @tier 3 — events-scoped. The display names of the people an event names by id. A name that is
 * an email is left out, since people UI never shows one.
 */

import { useEffect, useState } from 'react';
import { ApiRoute } from '@runkora/lib/routing/api-routes';

export function usePersonNames(ids: string[]): ReadonlyMap<string, string> {
  const key = [...new Set(ids)].sort().join(',');
  const [names, setNames] = useState<{ key: string; names: ReadonlyMap<string, string> }>({
    key: '',
    names: new Map(),
  });

  useEffect(() => {
    if (key === '') return;
    const controller = new AbortController();
    void fetch(ApiRoute.identityUserNames.GET(key.split(',')), {
      cache: 'no-store',
      signal: controller.signal,
    })
      .then((res) => (res.ok ? res.json() : null))
      .then((body: { data?: Record<string, string> } | null) => {
        const found = Object.entries(body?.data ?? {}).filter(([, name]) => !name.includes('@'));
        setNames({ key, names: new Map(found) });
      })
      // Without names the facts say a person was matched, and no more.
      .catch(() => undefined);
    return () => controller.abort();
  }, [key]);

  return names.key === key ? names.names : new Map();
}
