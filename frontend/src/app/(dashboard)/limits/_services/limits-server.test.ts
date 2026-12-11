import { describe, expect, it, vi, beforeEach } from 'vitest';
import { http, HttpResponse } from 'msw';
import { server } from '@runkora/test-utils';

vi.mock('@runkora/server/config', () => ({ config: { koraAgentsUrl: 'http://test-agents' } }));

import { loadTenantUsage } from './limits-server';

const URL = 'http://test-agents/api/v1/tenant/usage';

beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => {});
});

describe('loadTenantUsage', () => {
  it('forwards the token and returns the usage map', async () => {
    let auth: string | null = null;
    server.use(
      http.get(URL, ({ request }) => {
        auth = request.headers.get('Authorization');
        return HttpResponse.json({
          usage: { agents: { used: 1, limit: 2, level: 50, updatedAt: '2026-12-07T10:15:00Z' } },
          configured: { requestsPerMinute: 600 },
        });
      }),
    );
    const result = await loadTenantUsage('tok');
    expect(auth).toBe('Bearer tok');
    expect(result).toMatchObject({
      ok: true,
      data: { usage: { agents: { used: 1 } }, configured: { requestsPerMinute: 600 } },
    });
  });

  it('reads a missing map as no limits and no configured values', async () => {
    server.use(http.get(URL, () => HttpResponse.json({})));
    expect(await loadTenantUsage('tok')).toEqual({ ok: true, data: { usage: {}, configured: {} } });
  });

  it('reads a 403 as no access', async () => {
    server.use(
      http.get(URL, () => HttpResponse.json({ code: 'forbidden', message: 'no' }, { status: 403 })),
    );
    expect(await loadTenantUsage('tok')).toEqual({
      ok: false,
      status: 403,
      message: 'You do not have access to the tenant limits.',
    });
  });

  it('reads a failure as a retry sentence', async () => {
    server.use(http.get(URL, () => new HttpResponse('boom', { status: 500 })));
    expect(await loadTenantUsage('tok')).toMatchObject({ ok: false, status: 500 });
  });

  // The page keeps its last counts for a status of 500 or more, so a request that never reaches the
  // server has to read as one.
  it('reads a network failure as a status of 500 or more', async () => {
    server.use(http.get(URL, () => HttpResponse.error()));
    const result = await loadTenantUsage('tok');
    expect(result.ok).toBe(false);
    expect(result.ok ? 0 : result.status).toBeGreaterThanOrEqual(500);
  });
});
