import { expect, it, vi } from 'vitest';
import { NextRequest } from 'next/server';
import { GET } from './route';
import { fetchKeyUsage } from '../../(dashboard)/model-gateway/_services/usage-server';

vi.mock('@runkora/server/session', () => ({
  getSession: async () => ({ accessToken: 'token' }),
  isSessionValid: () => true,
}));
vi.mock('@runkora/server/services/identity-server', () => ({
  listPATsFromIdentity: async () => ({ ok: true, tokens: [] }),
}));
vi.mock('../../(dashboard)/model-gateway/_services/usage-server', () => ({
  fetchUsageFromGateway: async () => ({
    ok: true,
    records: [],
    hasNextPage: false,
    nextCursor: null,
    limit: 20,
  }),
  fetchKeyUsage: vi.fn(async () => ({ token_id: 'a', request_count: 4 })),
}));

it('loads a key summary once and skips it on cursor pages', async () => {
  const first = await GET(new NextRequest('https://console.test/api/usage?key=a'));
  expect((await first.json()).keyUsage).toEqual({ token_id: 'a', request_count: 4 });
  const next = await GET(new NextRequest('https://console.test/api/usage?key=a&cursor=later'));
  expect((await next.json()).keyUsage).toBeNull();
  expect(fetchKeyUsage).toHaveBeenCalledExactlyOnceWith('token', 'a');
});
