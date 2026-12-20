import { describe, expect, it, vi } from 'vitest';
import { http, HttpResponse } from 'msw';
import { server } from '@runkora/test-utils/msw/server';
import {
  fetchAllGrants,
  fetchRoles,
  fetchPermissionVocabulary,
  fetchScopesExplain,
  upsertRole,
} from './policy-server';

vi.mock('@runkora/server/config', () => ({
  config: { policyServiceUrl: 'http://policy.test', policyGatewayUrl: 'http://gateway.test' },
}));

it('requests dependency edges instead of the usage report when composing permissions', async () => {
  const entry = {
    scope: 'mcp:github:list_issues:use',
    requires: ['connection:github:issues:read'],
  };
  server.use(
    http.get('http://policy.test/policy/vocabulary', ({ request }) =>
      HttpResponse.json({
        scopes: new URL(request.url).searchParams.has('tenant_id') ? [] : [entry],
      }),
    ),
  );
  expect(await fetchPermissionVocabulary('caller')).toEqual({
    ok: true,
    data: { scopes: [entry] },
  });
});

it('normalizes the empty explanation before the first bundle is published', async () => {
  server.use(
    http.get('http://gateway.test/policy/scopes/explain', () =>
      HttpResponse.json({
        from_roles: null,
        from_grants: null,
        effective_scopes: null,
        principal_id: 'u1',
      }),
    ),
  );
  expect(await fetchScopesExplain('caller')).toEqual({
    ok: true,
    data: {
      from_roles: [],
      from_grants: [],
      effective_scopes: [],
      principal_id: 'u1',
    },
  });
});

it.each(['Updated', ''])(
  'reports a partial write when an older service ignores description %j',
  async (description) => {
    server.use(
      http.put('http://policy.test/policy/roles', () => HttpResponse.json({ role: 'ops' })),
    );
    const result = await upsertRole('caller', {
      role: 'ops',
      scopes: ['agents:read'],
      description,
    });
    expect(result).toMatchObject({
      ok: false,
      status: 502,
      message: expect.stringMatching(/Reload the page/),
    });
  },
);

it('accepts a confirmed clear and preserves the original description precondition', async () => {
  const update = {
    role: 'ops',
    scopes: ['agents:read'],
    description: '',
    expected_description: 'Original',
    expected_id: 'r1',
    expected_scopes: ['agents:read'],
  };
  let requestBody: unknown;
  server.use(
    http.put('http://policy.test/policy/roles', async ({ request }) => {
      requestBody = await request.json();
      return HttpResponse.json({ role: 'ops', description: '' });
    }),
  );
  const result = await upsertRole('caller', update);
  expect(result.ok).toBe(true);
  expect(requestBody).toEqual(update);
});

describe('complete permission collections', () => {
  it('counts only custom roles towards the offset', async () => {
    const offsets: number[] = [];
    server.use(
      http.get('http://policy.test/policy/roles', ({ request }) => {
        const offset = Number(new URL(request.url).searchParams.get('offset'));
        offsets.push(offset);
        return HttpResponse.json({
          roles:
            offset === 0
              ? [
                  { role: 'admin', reserved: true },
                  ...Array.from({ length: 500 }, (_, i) => ({ role: 'role-' + i })),
                ]
              : [{ role: 'last' }],
        });
      }),
    );
    const result = await fetchRoles('caller', 'tenant');
    expect(offsets).toEqual([0, 500]);
    expect(result.ok && result.data.roles).toHaveLength(502);
    expect(result.ok && result.data.roles.at(-1)?.role).toBe('last');
  });

  it('rejects an incomplete role list on a later failure', async () => {
    server.use(
      http.get('http://policy.test/policy/roles', ({ request }) =>
        new URL(request.url).searchParams.get('offset') === '0'
          ? HttpResponse.json({
              roles: Array.from({ length: 500 }, (_, i) => ({ role: 'role-' + i })),
            })
          : new HttpResponse(null, { status: 503 }),
      ),
    );
    expect(await fetchRoles('caller', 'tenant')).toMatchObject({ ok: false, status: 503 });
  });

  it.each(['complete', 'repeat', 'truncated', 'failed'])(
    'handles a %s second grants page',
    async (mode) => {
      server.use(
        http.get('http://policy.test/policy/grants', ({ request }) => {
          const offset = Number(new URL(request.url).searchParams.get('offset'));
          if (offset && mode === 'failed') return new HttpResponse(null, { status: 503 });
          const grants = offset
            ? mode === 'truncated'
              ? []
              : [{ id: mode === 'repeat' ? 'g0' : 'last' }]
            : Array.from({ length: 500 }, (_, i) => ({ id: 'g' + i }));
          return HttpResponse.json({ grants, total: 501, offset, limit: 500 });
        }),
      );
      const result = await fetchAllGrants('caller', 'tenant');
      if (mode === 'complete') {
        expect(result.ok && result.data).toHaveLength(501);
        expect(result.ok && result.data.at(-1)?.id).toBe('last');
      } else expect(result).toMatchObject({ ok: false, status: mode === 'failed' ? 503 : 502 });
    },
  );
});

it('restarts a drifting grant collection once and keeps the replacement pages in order', async () => {
  const offsets: number[] = [];
  server.use(
    http.get('http://policy.test/policy/grants', ({ request }) => {
      const offset = Number(new URL(request.url).searchParams.get('offset'));
      offsets.push(offset);
      const total = offsets.length === 1 ? 501 : 502;
      const grants = Array.from({ length: Math.min(500, total - offset) }, (_, i) => ({
        id: total + '-' + (offset + i),
      }));
      return HttpResponse.json({ grants, total, offset, limit: 500 });
    }),
  );
  const result = await fetchAllGrants('caller', 'tenant');
  expect(offsets).toEqual([0, 500, 0, 500]);
  expect(result.ok && result.data[0]?.id).toBe('502-0');
  expect(result.ok && result.data.at(-1)?.id).toBe('502-501');
});

it('bounds concurrent requests for later pages and assembles grants in service order', async () => {
  let active = 0,
    peak = 0;
  server.use(
    http.get('http://policy.test/policy/grants', async ({ request }) => {
      const offset = Number(new URL(request.url).searchParams.get('offset'));
      peak = Math.max(peak, ++active);
      await new Promise((resolve) => setTimeout(resolve, offset === 500 ? 18 : 3));
      active--;
      const grants = Array.from({ length: 500 }, (_, i) => ({ id: String(offset + i) }));
      return HttpResponse.json({ grants, total: 3000, offset, limit: 500 });
    }),
  );
  const result = await fetchAllGrants('caller', 'tenant');
  expect(peak).toBeGreaterThan(1);
  expect(peak).toBeLessThanOrEqual(4);
  expect(result.ok && result.data.map((g) => g.id)).toEqual(
    Array.from({ length: 3000 }, (_, i) => String(i)),
  );
});
