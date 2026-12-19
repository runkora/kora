'use client';
/** @tier 3 — dashboard-shell-scoped. Promote to src/components/ if a second feature needs this. */
import { useDisplay } from '../_preferences/preferences-context';
import { Stack } from '@runkora/hades';

/** The one content gutter for every dashboard page. */
export function PageGutter({ children }: { children: React.ReactNode }) {
  const { density } = useDisplay();
  return (
    <Stack data-density={density} padding="comfortable">
      {children}
    </Stack>
  );
}
