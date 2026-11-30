/** Integration tests for the /api/integrations BFF routes over stubbed upstream reads. */
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { NextRequest } from 'next/server';
import { ApiError } from '@runkora/server/api-error';

const mocks = vi.hoisted(() => ({
  loadIntegrations: vi.fn(),
  loadIntegration: vi.fn(),
  loadIntegrationMembers: vi.fn(),
}));
vi.mock('@runkora/server/session', () => ({
  getSession: vi.fn().mockResolvedValue({ accessToken: 'test-token' }),
  isSessionValid: vi.fn(),
}));
vi.mock('../../(dashboard)/integrations/_services/integrations-server', () => mocks);

import { isSessionValid } from '@runkora/server/session';
import { GET as list } from './route';
import { GET as detail } from './[name]/route';
import { GET as members } from './[name]/members/route';

const context = { params: Promise.resolve({ name: 'github-example-org' }) };
const request = (path: string) => new NextRequest(`http://localhost/api/integrations${path}`);

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(isSessionValid).mockReturnValue(true);
});

describe('/api/integrations routes', () => {
  it('refuse a caller with no session and read nothing', async () => {
    vi.mocked(isSessionValid).mockReturnValue(false);

    for (const res of [
      await list(request('')),
      await detail(request('/github-example-org'), context),
      await members(request('/github-example-org/members'), context),
    ]) {
      expect(res.status).toBe(401);
    }
    expect(mocks.loadIntegrations).not.toHaveBeenCalled();
    expect(mocks.loadIntegration).not.toHaveBeenCalled();
    expect(mocks.loadIntegrationMembers).not.toHaveBeenCalled();
  });

  it('return the list under data', async () => {
    const data = { integrations: [], linkCounts: null };
    mocks.loadIntegrations.mockResolvedValue(data);

    const res = await list(request(''));

    expect(await res.json()).toEqual({ data });
    expect(mocks.loadIntegrations).toHaveBeenCalledExactlyOnceWith('test-token');
  });

  it('pass an unknown integration through as 404 with its code', async () => {
    mocks.loadIntegration.mockRejectedValue(
      new ApiError(404, 'resource_not_found', 'integration not found'),
    );

    const res = await detail(request('/github-example-org'), context);

    expect(res.status).toBe(404);
    expect(await res.json()).toMatchObject({ code: 'resource_not_found' });
    expect(mocks.loadIntegration).toHaveBeenCalledWith('test-token', 'github-example-org');
  });

  it('forward one members page with its search, state and page', async () => {
    const page = { members: [], total: 0, linked: 0, page: 3, limit: 50 };
    mocks.loadIntegrationMembers.mockResolvedValue(page);

    const res = await members(
      request('/github-example-org/members?search=dana&state=linked&page=3'),
      context,
    );

    expect(await res.json()).toEqual({ data: page });
    expect(mocks.loadIntegrationMembers).toHaveBeenCalledExactlyOnceWith(
      'test-token',
      'github-example-org',
      { search: 'dana', state: 'linked', page: 3 },
    );
  });

  it('read everyone on page 1 for a state and a page it does not know', async () => {
    mocks.loadIntegrationMembers.mockResolvedValue({ members: [], total: 0, linked: 0 });

    for (const query of ['?state=everyone&page=x', '?page=0', '?page=-4', '']) {
      await members(request(`/github-example-org/members${query}`), context);
      expect(mocks.loadIntegrationMembers).toHaveBeenLastCalledWith(
        'test-token',
        'github-example-org',
        { search: '', state: '', page: 1 },
      );
    }
  });

  it('pass a refused members read through as 403', async () => {
    mocks.loadIntegrationMembers.mockRejectedValue(new ApiError(403, 'forbidden', 'forbidden'));

    const res = await members(request('/github-example-org/members'), context);

    expect(res.status).toBe(403);
    expect(await res.json()).toMatchObject({ code: 'forbidden' });
  });
});
