import 'server-only';
import { cache } from 'react';
import { config } from '@runkora/server/config';
import { mergeWithDefaults } from './preferences.schema';
import type { UserPreferences } from './preferences.schema';

/**
 * Fetch the user's stored preferences from the identity service.
 * Wrapped in React.cache() so multiple RSCs in the same request (layout + page)
 * share a single fetch rather than each issuing their own.
 */
export const loadPreferences = cache(
  async (accessToken: string): Promise<UserPreferences | null> => {
    try {
      const res = await fetch(`${config.koraApiUrl}/identity/preferences`, {
        headers: { Authorization: `Bearer ${accessToken}` },
        cache: 'no-store',
        signal: AbortSignal.timeout(500),
      });
      if (!res.ok) return null;
      const raw: unknown = await res.json();
      if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
      return mergeWithDefaults(raw as Record<string, unknown>);
    } catch {
      return null;
    }
  },
);

/** Read-only consumers can use defaults. The provider needs to know if the read failed. */
export async function getPreferences(accessToken: string) {
  return (await loadPreferences(accessToken)) ?? mergeWithDefaults({});
}
