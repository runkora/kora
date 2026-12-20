import { afterEach, expect, it, vi } from 'vitest';
import { loadPreferences } from './preferences-server';
import { PREFERENCE_DEFAULTS } from './preferences.schema';

vi.mock('@runkora/server/config', () => ({ config: { koraApiUrl: 'https://identity.test' } }));
afterEach(() => {
  vi.unstubAllGlobals();
});

it('distinguishes a new account from an unreadable preferences document', async () => {
  vi.stubGlobal(
    'fetch',
    vi
      .fn()
      .mockResolvedValueOnce(Response.json({}))
      .mockResolvedValueOnce(new Response(null, { status: 503 }))
      .mockRejectedValueOnce(new DOMException('timeout', 'TimeoutError'))
      .mockResolvedValueOnce(Response.json(null)),
  );
  expect(await loadPreferences('new')).toEqual(PREFERENCE_DEFAULTS);
  expect(await loadPreferences('unavailable')).toBeNull();
  expect(await loadPreferences('timeout')).toBeNull();
  expect(await loadPreferences('malformed')).toBeNull();
});
