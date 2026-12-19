import { afterEach, expect, it, vi } from 'vitest';
import { fetchKeyUsage } from './usage-server';

vi.mock('@runkora/server/config', () => ({
  config: { inferenceGatewayUrl: 'https://gateway.test' },
}));

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it('skips the stats request without a key', async () => {
  const fetch = vi.fn();
  vi.stubGlobal('fetch', fetch);
  expect(await fetchKeyUsage('token')).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
});

it('returns only the selected key summary', async () => {
  const stat = { token_id: 'key-a', request_count: 1, last_used: '2026-12-10T00:00:00Z' };
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => Response.json({ data: [stat] })),
  );
  expect(await fetchKeyUsage('token', 'key-a')).toEqual(stat);
  expect(await fetchKeyUsage('token', 'key-b')).toBeNull();
});

it('logs a status without the upstream response when stats fail', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => new Response('upstream details', { status: 503 })),
  );
  const warning = vi.spyOn(console, 'warn').mockImplementation(() => {});
  expect(await fetchKeyUsage('token', 'key-a')).toBeNull();
  expect(warning).toHaveBeenCalledWith('[fetchKeyUsage] Inference usage summary unavailable', {
    status: 503,
  });
});
