'use client';

/**
 * @tier 3 — triggers-scoped. The people the person filter offers: everyone a loaded delivery's
 * sender was matched to. People stay offered once seen, so picking one does not empty the list.
 */

import { useMemo, useState } from 'react';
import type { DeliveryRow } from '../_types';

interface SenderPerson {
  id: string;
  name: string;
}

/** `viewer` is left out, since the filter offers them as "From me". */
export function useSenderPeople(deliveries: DeliveryRow[], viewer?: string): SenderPerson[] {
  const [seen, setSeen] = useState<ReadonlyMap<string, string>>(new Map());
  const fresh = deliveries.flatMap((d) => {
    const s = d.sender;
    return s?.matched && s.userId !== null && s.name !== null && !seen.has(s.userId)
      ? [[s.userId, s.name] as const]
      : [];
  });
  // Recorded during render, so the new people show in the same pass as the rows.
  if (fresh.length > 0) setSeen(new Map([...seen, ...fresh]));
  return useMemo(
    () =>
      [...seen]
        .filter(([id]) => id !== viewer)
        .map(([id, name]) => ({ id, name }))
        .sort((a, b) => a.name.localeCompare(b.name)),
    [seen, viewer],
  );
}
