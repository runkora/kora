/**
 * Integration tests for GET /api/trigger-deliveries: the route copies an explicit list of
 * filters to kora-triggers, so each filter needs a test that it is forwarded.
 */
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { http, HttpResponse } from 'msw';
import { NextRequest } from 'next/server';
import { server } from '@runkora/test-utils';

vi.mock('@runkora/server/config', () => ({
  config: { koraTriggersUrl: 'http://test-triggers-svc' },
}));

vi.mock('@runkora/server/session', () => ({
  getSession: vi.fn(),
  isSessionValid: vi.fn().mockReturnValue(true),
}));

import { GET } from './route';
import { getSession } from '@runkora/server/session';

describe('GET /api/trigger-deliveries', () => {
  beforeEach(() => {
    vi.mocked(getSession).mockResolvedValue({
      user: { sub: 'test-sub', email: 'test@runkora.test', name: 'Test' },
      accessToken: 'test-access-token',
      refreshToken: 'test-refresh',
      expiresAt: Math.floor(Date.now() / 1000) + 3600,
      tenantId: 'test-tenant',
      permissions: { scopes: ['triggers:read'], evaluatedAt: 0 },
    } as never);
  });

  it('forwards the person filter and returns the page', async () => {
    let query: URLSearchParams | undefined;
    server.use(
      http.get('http://test-triggers-svc/trigger-deliveries', ({ request }) => {
        query = new URL(request.url).searchParams;
        return HttpResponse.json({ deliveries: [], next_cursor: '' });
      }),
    );

    const res = await GET(
      new NextRequest('http://localhost/api/trigger-deliveries?sender_user=me&status=failed'),
      { params: Promise.resolve({}) } as never,
    );

    expect(res.status).toBe(200);
    expect(query?.get('sender_user')).toBe('me');
    expect(query?.get('status')).toBe('failed');
  });
});
