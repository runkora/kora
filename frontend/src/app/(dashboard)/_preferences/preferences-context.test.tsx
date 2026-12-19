import { act, renderHook } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import {
  PreferencesProvider,
  useDisplay,
  useListSize,
  usePreferences,
} from './preferences-context';
import { PREFERENCE_DEFAULTS, mergeWithDefaults, type UserPreferences } from './preferences.schema';

function provider(initialPreferences: UserPreferences | null) {
  return function Wrapper({ children }: { children: ReactNode }) {
    return (
      <PreferencesProvider initialPreferences={initialPreferences}>{children}</PreferencesProvider>
    );
  };
}

afterEach(() => {
  vi.unstubAllGlobals();
});

it('keeps list defaults outside the provider and adds the saved size once in order', () => {
  const useOptions = () => ({
    display: useDisplay(),
    options: useListSize([10, 50], 10),
    existing: useListSize([10, 25], 10),
  });
  const fallback = renderHook(useOptions);
  expect(fallback.result.current.display).toEqual(PREFERENCE_DEFAULTS.display);
  expect(fallback.result.current.options).toEqual({
    defaultPageSize: 10,
    pageSizeOptions: [10, 50],
  });
  const { result } = renderHook(useOptions, {
    wrapper: provider(mergeWithDefaults({ tables: { defaultPageSize: 25 } })),
  });
  expect(result.current.options).toEqual({ defaultPageSize: 25, pageSizeOptions: [10, 25, 50] });
  expect(result.current.existing.pageSizeOptions).toEqual([10, 25]);
});

it('keeps edits local when the initial document could not be read', async () => {
  const fetch = vi.fn();
  vi.stubGlobal('fetch', fetch);
  const { result } = renderHook(usePreferences, { wrapper: provider(null) });
  act(() =>
    result.current.updatePreferences((prev) => ({
      ...prev,
      skills: { ...prev.skills, favouriteSkills: ['new'] },
    })),
  );
  expect(result.current.preferences.skills.favouriteSkills).toEqual(['new']);
  await act(async () => {
    await result.current.flush();
    result.current.retry();
  });
  expect(fetch).not.toHaveBeenCalled();
  expect(result.current.saveState).toBe('idle');
});

it('retries a failed save and retains values from the loaded document', async () => {
  const fetch = vi.fn().mockResolvedValueOnce({ ok: false }).mockResolvedValueOnce({ ok: true });
  vi.stubGlobal('fetch', fetch);
  const { result } = renderHook(usePreferences, {
    wrapper: provider(mergeWithDefaults({ skills: { favouriteSkills: ['old'] } })),
  });
  act(() =>
    result.current.updatePreferences((prev) => ({
      ...prev,
      display: { ...prev.display, clock: '24' },
    })),
  );
  expect(result.current.saveState).toBe('saving');
  await act(async () => {
    await result.current.flush();
  });
  expect(result.current.saveState).toBe('failed');
  await act(async () => {
    result.current.retry();
    await result.current.flush();
  });
  expect(result.current.saveState).toBe('saved');
  expect(fetch).toHaveBeenCalledTimes(2);
  expect(JSON.parse(fetch.mock.calls[1][1].body)).toEqual({
    skills: { favouriteSkills: ['old'] },
    display: { clock: '24' },
  });
});
