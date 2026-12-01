'use client';

/**
 * @tier 3 — policy-scoped. The trigger sources behind `trigger-source:<id>` principals, by
 * principal id, for the grants page's names and owner links.
 */

import { createContext, useContext } from 'react';
import type { GrantSource } from '../_utils/grant-identity';

const GrantSources = createContext<Record<string, GrantSource>>({});

export const GrantSourcesProvider = GrantSources.Provider;

export function useGrantSources(): Record<string, GrantSource> {
  return useContext(GrantSources);
}
