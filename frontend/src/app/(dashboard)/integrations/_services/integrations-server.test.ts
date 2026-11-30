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

  it('returns the list without counts when identity cannot be reached', async () => {
    agentsGet.mockResolvedValue({ integrations: [GITHUB] });
    identityGet.mockRejectedValue(new TypeError('fetch failed'));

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

  it('throws the not found answer', async () => {
    agentsGet.mockRejectedValue(new ApiError(404, 'not_found', 'not found'));

    await expect(loadIntegration('token', 'missing')).rejects.toMatchObject({ status: 404 });
  });
});

describe('loadIntegrationMembers', () => {
  it('reads one page with the search and the filter', async () => {
    const page = { members: [], total: 0, linked: 7, page: 2, limit: 50 };
    identityGet.mockResolvedValue(page);

    const query = { search: 'dana lee', state: 'linked' as const, page: 2 };
    expect(await loadIntegrationMembers('token', 'github-example-org', query)).toEqual(page);
    expect(identityGet).toHaveBeenCalledTimes(1);
    expect(identityGet).toHaveBeenCalledWith(
      '/identity/integrations/github-example-org/members?page=2&limit=50&search=dana+lee&state=linked',
      AUTH,
    );
  });

  it('leaves an empty search and filter out', async () => {
    identityGet.mockResolvedValue({ members: [], total: 0, linked: 0, page: 1, limit: 50 });

    await loadIntegrationMembers('token', 'github-example-org', { search: '', state: '', page: 1 });
    expect(identityGet).toHaveBeenCalledWith(
      '/identity/integrations/github-example-org/members?page=1&limit=50',
      AUTH,
    );
  });

  it('throws the refusal of a caller who cannot read the tenant people', async () => {
    identityGet.mockRejectedValue(new ApiError(403, 'forbidden', 'forbidden'));

    await expect(
      loadIntegrationMembers('token', 'github-example-org', { search: '', state: '', page: 1 }),
    ).rejects.toMatchObject({ status: 403 });
  });
});
