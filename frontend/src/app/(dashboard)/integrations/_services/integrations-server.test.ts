import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '@runkora/server/api-error';

const agentsGet = vi.hoisted(() => vi.fn());
const identityGet = vi.hoisted(() => vi.fn());

vi.mock('@runkora/server/client', async () => ({
  ApiError: (await import('@runkora/server/api-error')).ApiError,
  koraClient: { get: identityGet },
}));
vi.mock('@runkora/server/agents-client', () => ({ agentsClient: () => ({ get: agentsGet }) }));

import { loadIntegration, loadIntegrationMembers, loadIntegrations } from './integrations-server';

const GITHUB = { name: 'github-example-org', provider: 'github', display_name: 'example-org' };
const AUTH = { Authorization: 'Bearer token' };

beforeEach(() => vi.clearAllMocks());

describe('loadIntegrations', () => {
  it('returns the list with the linked-people counts', async () => {
    const counts = { members: 12, linked: { 'github-example-org': 8 } };
    agentsGet.mockResolvedValue({ integrations: [GITHUB] });
    identityGet.mockResolvedValue(counts);

    expect(await loadIntegrations('token')).toEqual({ integrations: [GITHUB], linkCounts: counts });
    expect(agentsGet).toHaveBeenCalledWith('/api/v1/integrations');
    expect(identityGet).toHaveBeenCalledWith('/identity/integration-link-counts', AUTH);
  });

  it('returns the list without counts when identity refuses them', async () => {
    agentsGet.mockResolvedValue({ integrations: [GITHUB] });
    identityGet.mockRejectedValue(new ApiError(403, 'forbidden', 'forbidden'));

    expect(await loadIntegrations('token')).toEqual({ integrations: [GITHUB], linkCounts: null });
  });

  it('throws the refusal of the list itself', async () => {
    agentsGet.mockRejectedValue(new ApiError(403, 'forbidden', 'forbidden'));
    identityGet.mockResolvedValue({ members: 0, linked: {} });

    await expect(loadIntegrations('token')).rejects.toMatchObject({ status: 403 });
  });
});

describe('loadIntegration', () => {
  it('reads one integration by its encoded name', async () => {
    agentsGet.mockResolvedValue(GITHUB);

    expect(await loadIntegration('token', 'a/b')).toEqual(GITHUB);
    expect(agentsGet).toHaveBeenCalledWith('/api/v1/integrations/a%2Fb');
  });
});

describe('loadIntegrationMembers', () => {
  it.each([
    {
      query: { search: 'dana lee', state: 'linked' as const, page: 2 },
      path: '/identity/integrations/github-example-org/members?page=2&limit=50&search=dana+lee&state=linked',
    },
    {
      query: { search: '', state: '' as const, page: 1 },
      path: '/identity/integrations/github-example-org/members?page=1&limit=50',
    },
  ])('reads one page as $path', async ({ query, path }) => {
    const page = { members: [], total: 0, linked: 7, page: query.page, limit: 50 };
    identityGet.mockResolvedValue(page);

    expect(await loadIntegrationMembers('token', 'github-example-org', query)).toEqual(page);
    expect(identityGet).toHaveBeenCalledTimes(1);
    expect(identityGet).toHaveBeenCalledWith(path, AUTH);
  });
});
