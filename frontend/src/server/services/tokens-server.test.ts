import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import { http, HttpResponse } from 'msw';
import { server } from '@runkora/test-utils/msw/server';

/**
 * Unit tests for fetchAllTenantUsers — walks pages of the identity
 * GET /identity/users endpoint until every user in the tenant has been
 * collected, since the identity API clamps `limit` to 100 server-side and
 * returns only one page per call (see issue #221: users past position 100,
 * sorted by display_name, were silently dropped when the caller assumed a
 * single limit=500 request returned everyone).
 */

const API_URL = 'http://kora-api.test';

function user(id: string) {
  return { id, email: `${id}@example.com`, display_name: id };
}

let fetchAllTenantUsers: typeof import('./tokens-server').fetchAllTenantUsers;

beforeAll(async () => {
  vi.stubEnv('KORA_API_URL', API_URL);
  vi.stubEnv('KORA_TRIGGERS_URL', 'http://kora-triggers.test');
  vi.stubEnv('INFERENCE_GATEWAY_URL', 'http://inference-gateway.test');
  vi.stubEnv('POLICY_GATEWAY_URL', 'http://policy-service.test');
  vi.stubEnv('POLICY_SERVICE_URL', 'http://policy-service.test');
  vi.stubEnv('KORA_AGENTS_URL', 'http://kora-agents.test');
  vi.stubEnv('TOOL_GATEWAY_URL', 'http://tool-gateway.test');
  vi.stubEnv('SKILLS_SERVICE_URL', 'http://skills-service.test/v1');
  vi.stubEnv('KORA_EVENTS_URL', 'http://kora-events.test/v1');

  ({ fetchAllTenantUsers } = await import('./tokens-server'));
});

afterAll(() => {
  vi.unstubAllEnvs();
});

describe('fetchAllTenantUsers', () => {
  it('returns all users when the tenant has a single page', async () => {
    server.use(
      http.get(`${API_URL}/identity/users`, ({ request }) => {
        const url = new URL(request.url);
        expect(url.searchParams.get('page')).toBe('1');
        expect(url.searchParams.get('limit')).toBe('100');
        return HttpResponse.json({
          users: [user('u1'), user('u2')],
          total: 2,
          page: 1,
          limit: 100,
        });
      }),
    );

    const result = await fetchAllTenantUsers('token-abc');

    expect(result.ok).toBe(true);
    if (result.ok) {
      expect(result.users.map((u) => u.id)).toEqual(['u1', 'u2']);
    }
  });

  it('walks additional pages until every user has been collected', async () => {
    const allUsers = Array.from({ length: 101 }, (_, i) => user(`u${i + 1}`));
    let requestCount = 0;

    server.use(
      http.get(`${API_URL}/identity/users`, ({ request }) => {
        requestCount++;
        const url = new URL(request.url);
        const page = Number(url.searchParams.get('page'));
        const limit = Number(url.searchParams.get('limit'));
        const start = (page - 1) * limit;
        return HttpResponse.json({
          users: allUsers.slice(start, start + limit),
          total: allUsers.length,
          page,
          limit,
        });
      }),
    );

    const result = await fetchAllTenantUsers('token-abc');

    expect(requestCount).toBe(2);
    expect(result.ok).toBe(true);
    if (result.ok) {
      expect(result.users).toHaveLength(101);
      expect(result.users.map((u) => u.id)).toEqual(allUsers.map((u) => u.id));
    }
  });

  it('stops once the accumulated users reach total, without an extra request', async () => {
    let requestCount = 0;
    server.use(
      http.get(`${API_URL}/identity/users`, () => {
        requestCount++;
        return HttpResponse.json({
          users: [user('u1')],
          total: 1,
          page: 1,
          limit: 100,
        });
      }),
    );

    const result = await fetchAllTenantUsers('token-abc');

    expect(requestCount).toBe(1);
    expect(result.ok).toBe(true);
  });

  it('returns ok:false when a page request fails', async () => {
    server.use(
      http.get(`${API_URL}/identity/users`, () => new HttpResponse('boom', { status: 500 })),
    );

    const result = await fetchAllTenantUsers('token-abc');

    expect(result.ok).toBe(false);
  });
});

describe('updatePATScopesInIdentity', () => {
  const request = { scopes: ['agents:read'], expected_revision: 'v1' };
  const url = API_URL + '/identity/tokens/key/scopes';

  it('sends the original revision and preserves conflict guidance', async () => {
    const { updatePATScopesInIdentity } = await import('./tokens-server');
    const message = 'This key changed. Refresh the page.';
    server.use(
      http.patch(url, async ({ request: incoming }) => {
        expect(await incoming.json()).toEqual(request);
        return HttpResponse.json({ code: 'conflict', message }, { status: 409 });
      }),
    );
    expect(await updatePATScopesInIdentity('token', 'key', request)).toEqual({
      ok: false,
      status: 409,
      message,
    });
  });

  it('preserves the cleanup warning from Identity on a server error', async () => {
    const { updatePATScopesInIdentity } = await import('./tokens-server');
    const message =
      'A grant could not be removed. This key may have more permissions than shown. Revoke it and create a new key.';
    server.use(
      http.patch(url, () => HttpResponse.json({ code: 'internal', message }, { status: 500 })),
    );
    expect(await updatePATScopesInIdentity('token', 'key', request)).toEqual({
      ok: false,
      status: 500,
      message,
    });
  });
  it('warns when an upstream error has only HTTP status text', async () => {
    const { updatePATScopesInIdentity } = await import('./tokens-server');
    server.use(
      http.patch(url, () => new HttpResponse(null, { status: 502, statusText: 'Bad Gateway' })),
    );
    expect(await updatePATScopesInIdentity('token', 'key', request)).toMatchObject({
      ok: false,
      status: 502,
      message: expect.stringContaining('revoke the key'),
    });
  });

  it('does not claim success or request a retry on a lost response', async () => {
    const { updatePATScopesInIdentity } = await import('./tokens-server');
    server.use(http.patch(url, () => HttpResponse.error()));
    expect(await updatePATScopesInIdentity('token', 'key', request)).toMatchObject({
      ok: false,
      status: 502,
      message: expect.stringContaining('revoke the key'),
    });
  });
});

describe('grant attribution', () => {
  const ids = Array.from({ length: 101 }, (_, i) => 'id-' + i);
  it.each([false, true])(
    'deduplicates key lookups and propagates later errors (failure %s)',
    async (failed) => {
      const { fetchPATAttribution } = await import('./tokens-server');
      const batches: string[][] = [];
      server.use(
        http.get(API_URL + '/identity/tokens/attribution', ({ request }) => {
          const batch = new URL(request.url).searchParams.get('ids')!.split(',');
          batches.push(batch);
          if (failed && batches.length === 2) return new HttpResponse(null, { status: 403 });
          return HttpResponse.json({
            attribution: Object.fromEntries(batch.map((id) => [id, { pat_name: id }])),
          });
        }),
      );
      const result = await fetchPATAttribution('caller', [...ids, ids[0]!]);
      expect(batches).toEqual([ids.slice(0, 100), ids.slice(100)]);
      if (failed) expect(result).toMatchObject({ ok: false, status: 403 });
      else expect(result.ok && Object.keys(result.attribution)).toEqual(ids);
    },
  );
  it('resolves a directory recipient beyond the first 100 IDs', async () => {
    const { fetchUsersByIDs } = await import('./tokens-server');
    server.use(
      http.get(API_URL + '/identity/users', ({ request }) => {
        const batch = new URL(request.url).searchParams.get('ids')!.split(',');
        if (batch.length > 100) return new HttpResponse(null, { status: 400 });
        return HttpResponse.json({ users: batch.map(user) });
      }),
    );
    expect(await fetchUsersByIDs('caller', ids)).toEqual({ ok: true, users: ids.map(user) });
  });
});

it('bounds directory lookups and returns deduplicated IDs in input order', async () => {
  const { fetchUsersByIDs } = await import('./tokens-server');
  const ids = Array.from({ length: 501 }, (_, i) => 'user-' + i);
  let active = 0,
    peak = 0;
  server.use(
    http.get(`${API_URL}/identity/users`, async ({ request }) => {
      const batch = new URL(request.url).searchParams.get('ids')!.split(',');
      peak = Math.max(peak, ++active);
      await new Promise((resolve) => setTimeout(resolve, batch[0] === ids[0] ? 18 : 3));
      active--;
      return HttpResponse.json({ users: batch.map(user) });
    }),
  );
  const result = await fetchUsersByIDs('token', [...ids, ids[0]!]);
  expect(peak).toBeGreaterThan(1);
  expect(peak).toBeLessThanOrEqual(4);
  expect(result.ok && result.users.map((u) => u.id)).toEqual(ids);
});
