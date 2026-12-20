import { expect, it, vi } from 'vitest';
import { http, HttpResponse } from 'msw';
import { server } from '@runkora/test-utils/msw/server';
import { fetchPermissionVocabulary, fetchScopesExplain, upsertRole } from './policy-server';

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
