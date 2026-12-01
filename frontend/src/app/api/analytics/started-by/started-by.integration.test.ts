/** Integration tests for GET /api/analytics/started-by: the window it asks for, and refusals. */
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { http, HttpResponse } from 'msw';
import { NextRequest } from 'next/server';
import { server } from '@runkora/test-utils';

vi.mock('@runkora/server/config', () => ({
  config: { inferenceGatewayUrl: 'http://test-gateway' },
}));

vi.mock('@runkora/server/session', () => ({
  getSession: vi.fn(),
  isSessionValid: vi.fn().mockReturnValue(true),
}));

import { GET } from './route';
import { getSession } from '@runkora/server/session';

const call = (query: string) =>
  GET(new NextRequest(`http://localhost/api/analytics/started-by${query}`), {
    params: Promise.resolve({}),
  } as never);

describe('GET /api/analytics/started-by', () => {
  beforeEach(() => {
    vi.mocked(getSession).mockResolvedValue({
      user: { sub: 'test-sub', email: 'test@runkora.test', name: 'Test' },
      accessToken: 'test-access-token',
      refreshToken: 'test-refresh',
      expiresAt: Math.floor(Date.now() / 1000) + 3600,
      tenantId: 'test-tenant',
      permissions: { scopes: ['platform:analytics:read'], evaluatedAt: 0 },
    } as never);
  });

  it('asks the gateway for the window and answers with its people', async () => {
    let days: string | null = null;
    server.use(
      http.get('http://test-gateway/analytics/started-by', ({ request }) => {
        days = new URL(request.url).searchParams.get('days');
        return HttpResponse.json({ people: [{ user_id: 'u1', display_name: 'Maya Chen' }] });
      }),
    );
    const res = await call('?days=90');
    expect(res.status).toBe(200);
    expect(days).toBe('90');
    expect((await res.json()).data.people[0].display_name).toBe('Maya Chen');
  });

  it('leaves the window to the gateway, which refuses one it does not take', async () => {
    let days: string | null = null;
    server.use(
      http.get('http://test-gateway/analytics/started-by', ({ request }) => {
        days = new URL(request.url).searchParams.get('days');
        return HttpResponse.json({ code: 'invalid_param' }, { status: 400 });
      }),
    );
    expect((await call('?days=12')).status).toBe(400);
    expect(days).toBe('12');
  });

  it('passes a refusal through', async () => {
    server.use(
      http.get('http://test-gateway/analytics/started-by', () =>
        HttpResponse.json({ code: 'forbidden' }, { status: 403 }),
      ),
    );
    expect((await call('?days=7')).status).toBe(403);
  });
});
