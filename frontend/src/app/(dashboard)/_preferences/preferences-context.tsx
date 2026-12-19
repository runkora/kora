'use client';

import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';

import type { UserPreferences } from './preferences.schema';
import { PREFERENCE_DEFAULTS, serializeSparse } from './preferences.schema';

// ── Types ─────────────────────────────────────────────────────────────────────

interface PreferencesContextValue {
  preferences: UserPreferences;
  saveState: 'idle' | 'saving' | 'saved' | 'failed';
  retry: () => void;
  /**
   * Apply a preferences update immediately (optimistic) and schedule a
   * debounced PUT to the backend (500 ms).
   */
  updatePreferences: (updater: (prev: UserPreferences) => UserPreferences) => void;
  /** Sends a pending save at once and resolves when the last save has landed. */
  flush: () => Promise<void>;
}

// ── Context ───────────────────────────────────────────────────────────────────

const PreferencesContext = createContext<PreferencesContextValue | null>(null);

// ── Provider ──────────────────────────────────────────────────────────────────

interface PreferencesProviderProps {
  initialPreferences: UserPreferences | null;
  children: ReactNode;
}

export function PreferencesProvider({ initialPreferences, children }: PreferencesProviderProps) {
  // A PUT replaces the entire document. Never persist a fallback over an unread one.
  const canSave = initialPreferences !== null;
  const [preferences, setPreferences] = useState<UserPreferences>(
    initialPreferences ?? PREFERENCE_DEFAULTS,
  );
  const debounceRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const [saveState, setSaveState] = useState<PreferencesContextValue['saveState']>('idle');
  const initial = useRef(preferences);
  const latest = useRef(preferences);
  const pendingBody = useRef<string | null>(null);
  const lastSave = useRef<Promise<void>>(Promise.resolve());

  const save = useCallback((body: string) => {
    const snapshot = latest.current;
    pendingBody.current = null;
    // Saves run one after another: an earlier document can never land after a later one.
    lastSave.current = lastSave.current.then(() =>
      fetch('/api/preferences', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body,
      }).then(
        (response) => {
          if (snapshot === latest.current) setSaveState(response.ok ? 'saved' : 'failed');
        },
        () => {
          if (snapshot === latest.current) setSaveState('failed');
        },
      ),
    );
    return lastSave.current;
  }, []);

  useEffect(() => {
    // Skip the initial mount — preferences were just seeded from SSR.
    if (!canSave || preferences === initial.current) return;
    latest.current = preferences;
    if (debounceRef.current) clearTimeout(debounceRef.current);
    const body = JSON.stringify(serializeSparse(preferences));
    pendingBody.current = body;
    debounceRef.current = setTimeout(() => void save(body), 500);
    return () => {
      if (debounceRef.current) clearTimeout(debounceRef.current);
    };
  }, [canSave, preferences, save]);

  const flush = useCallback(() => {
    if (pendingBody.current === null) return lastSave.current;
    if (debounceRef.current) clearTimeout(debounceRef.current);
    return save(pendingBody.current);
  }, [save]);

  const updatePreferences = useCallback(
    (updater: (prev: UserPreferences) => UserPreferences) => {
      if (canSave) setSaveState('saving');
      setPreferences(updater);
    },
    [canSave],
  );

  const retry = () => {
    if (!canSave) return;
    setSaveState('saving');
    void save(JSON.stringify(serializeSparse(preferences)));
  };
  return (
    <PreferencesContext.Provider
      value={{ preferences, updatePreferences, flush, saveState, retry }}
    >
      {children}
    </PreferencesContext.Provider>
  );
}

// ── Hook ──────────────────────────────────────────────────────────────────────

export function usePreferences(): PreferencesContextValue {
  const ctx = useContext(PreferencesContext);
  if (!ctx) throw new Error('usePreferences must be used inside <PreferencesProvider>');
  return ctx;
}

/** Also used by standalone lists and stories outside the dashboard shell. */
export function useDisplay() {
  return useContext(PreferencesContext)?.preferences.display ?? PREFERENCE_DEFAULTS.display;
}

export function useListSize(options: readonly number[], defaultSize: number) {
  const chosen = useContext(PreferencesContext)?.preferences.tables.defaultPageSize;
  return {
    defaultPageSize: chosen ?? defaultSize,
    pageSizeOptions:
      chosen && !options.includes(chosen) ? [...options, chosen].sort((a, b) => a - b) : options,
  };
}
