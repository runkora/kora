'use client';

import { createContext, useContext } from 'react';
import { useBundles, type BundlesStateShape } from '../_hooks/use-bundles';
import type { BundleRow, SkillsLoadError } from '../_types';

const BundlesContext = createContext<BundlesStateShape | null>(null);

interface BundlesProviderProps {
  initialData: BundleRow[];
  initialError: SkillsLoadError | null;
  children: React.ReactNode;
}

export function BundlesProvider({ initialData, initialError, children }: BundlesProviderProps) {
  const state = useBundles(initialData, initialError);
  return <BundlesContext.Provider value={state}>{children}</BundlesContext.Provider>;
}

export function useBundlesContext(): BundlesStateShape {
  const ctx = useContext(BundlesContext);
  if (!ctx) throw new Error('useBundlesContext must be used inside <BundlesProvider>');
  return ctx;
}
