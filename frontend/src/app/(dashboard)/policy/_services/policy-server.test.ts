import { beforeEach, describe, expect, it, vi } from 'vitest';
import { http, HttpResponse } from 'msw';
import { server } from '@runkora/test-utils';

vi.mock('@runkora/server/config', () => ({
  config: { policyServiceUrl: 'http://test-policy' },
}));

import { upsertRole } from './policy-server';

const URL = 'http://test-policy/policy/roles';

beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => {});
});

// A refused write shows the message the API sends. A tenant limit names the limit and its value, so the
// page shows that sentence and not the raw body.
describe('a refused policy write', () => {
  const save = () => upsertRole('tok', { role: 'ml-engineer', scopes: ['agents:read'] });

  it('returns the API message of a LIMIT_EXCEEDED refusal', async () => {
    server.use(
      http.put(URL, () =>
        HttpResponse.json(
          { code: 'LIMIT_EXCEEDED', message: 'the tenant limit of 5 roles is reached' },
          { status: 403 },
        ),
      ),
    );
    expect(await save()).toEqual({
      ok: false,
      status: 403,
      message: 'the tenant limit of 5 roles is reached',
    });
  });

  it('keeps the managed-in-git text for a declarative refusal', async () => {
    server.use(
      http.put(URL, () =>
        HttpResponse.json({ code: 'api_authoring_disabled', message: 'api' }, { status: 403 }),
      ),
    );
    const result = await save();
    expect(result).toMatchObject({ ok: false, status: 403 });
    expect(result.ok ? '' : result.message).not.toBe('api');
  });

  it('falls back to the body when a LIMIT_EXCEEDED refusal carries no message', async () => {
    server.use(
      http.put(URL, () =>
        HttpResponse.json({ code: 'LIMIT_EXCEEDED', message: '' }, { status: 403 }),
      ),
    );
    const result = await save();
    expect(result).toMatchObject({ ok: false, status: 403 });
    expect(result.ok ? '' : result.message).toContain('LIMIT_EXCEEDED');
  });

  it('falls back to the body for a body that is not JSON', async () => {
    server.use(http.put(URL, () => new HttpResponse('denied', { status: 403 })));
    expect(await save()).toEqual({ ok: false, status: 403, message: 'denied' });
  });
});
