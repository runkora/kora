/** Integration tests for the linked accounts BFF routes over stubbed identity calls. */
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { NextRequest } from 'next/server';
import { ApiError } from '@runkora/server/api-error';

const mocks = vi.hoisted(() => ({
  listIntegrationLinks: vi.fn(),
  startIntegrationLink: vi.fn(),
  removeIntegrationLink: vi.fn(),
}));
vi.mock('@runkora/server/session', () => ({
  getSession: vi.fn().mockResolvedValue({ accessToken: 'test-token' }),
  isSessionValid: vi.fn(),
}));
vi.mock('../../(dashboard)/profile/_services/integration-links-server', () => mocks);

import { isSessionValid } from '@runkora/server/session';
import { GET as list } from './route';
import { DELETE as unlink } from '../integrations/[name]/link/route';
import { POST as start } from '../integrations/[name]/link/start/route';

const context = { params: Promise.resolve({ name: 'github-example-org' }) };
const request = (path: string, method = 'GET') =>
  new NextRequest(`http://localhost/api${path}`, { method });

const calls = {
  list: () => list(request('/integration-links')),
  unlink: () => unlink(request('/integrations/github-example-org/link', 'DELETE'), context),
  start: () => start(request('/integrations/github-example-org/link/start', 'POST'), context),
};

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(isSessionValid).mockReturnValue(true);
});

describe('linked accounts routes', () => {
  it('refuse a caller with no session and call nothing', async () => {
    vi.mocked(isSessionValid).mockReturnValue(false);

    for (const call of Object.values(calls)) expect((await call()).status).toBe(401);
    for (const mock of Object.values(mocks)) expect(mock).not.toHaveBeenCalled();
  });

  it('return the links under data', async () => {
    const links = [{ integration: 'slack-engineering', provider: 'slack', state: 'none' }];
    mocks.listIntegrationLinks.mockResolvedValue(links);

    expect(await (await calls.list()).json()).toEqual({ data: links });
    expect(mocks.listIntegrationLinks).toHaveBeenCalledExactlyOnceWith('test-token');
  });

  it('return the sign-in address of a started link', async () => {
    mocks.startIntegrationLink.mockResolvedValue('https://github.com/login/oauth/authorize?x');

    expect(await (await calls.start()).json()).toEqual({
      data: { authorize_url: 'https://github.com/login/oauth/authorize?x' },
    });
    expect(mocks.startIntegrationLink).toHaveBeenCalledExactlyOnceWith(
      'test-token',
      'github-example-org',
    );
  });

  it('pass a refused start through with its code', async () => {
    mocks.startIntegrationLink.mockRejectedValue(
      new ApiError(409, 'linking_not_supported', 'not supported'),
    );

    const res = await calls.start();

    expect(res.status).toBe(409);
    expect(await res.json()).toMatchObject({ code: 'linking_not_supported' });
  });

  it('answer an unlink with 204 and no body', async () => {
    mocks.removeIntegrationLink.mockResolvedValue(undefined);

    const res = await calls.unlink();

    expect(res.status).toBe(204);
    expect(await res.text()).toBe('');
    expect(mocks.removeIntegrationLink).toHaveBeenCalledExactlyOnceWith(
      'test-token',
      'github-example-org',
    );
  });

  it('pass a missing link through as 404', async () => {
    mocks.removeIntegrationLink.mockRejectedValue(
      new ApiError(404, 'resource_not_found', 'no linked account for this integration'),
    );

    const res = await calls.unlink();

    expect(res.status).toBe(404);
    expect(await res.json()).toMatchObject({ code: 'resource_not_found' });
  });
});
