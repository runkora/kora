'use client';

import { useState } from 'react';
import { Button, Stack } from '@runkora/hades';
import { SHOWN_FIRST } from '../_types';

/** The first items of a list and a "+N more" button that shows the rest, or null when nothing is hidden. */
export function useShowMore<T>(items: T[]): { shown: T[]; more: React.ReactNode } {
  const [all, setAll] = useState(false);
  const hidden = all ? 0 : Math.max(0, items.length - SHOWN_FIRST);
  return {
    shown: hidden ? items.slice(0, SHOWN_FIRST) : items,
    more: hidden ? (
      <Stack direction="horizontal">
        <Button variant="ghost" size="xs" onClick={() => setAll(true)}>
          +{hidden} more
        </Button>
      </Stack>
    ) : null,
  };
}
