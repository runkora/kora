import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '@runkora/server/api-error';

const agentsGet = vi.hoisted(() => vi.fn());
const identityGet = vi.hoisted(() => vi.fn());

vi.mock('@runkora/server/client', async () => ({
  ApiError: (await import('@runkora/server/api-error')).ApiError,
  koraClient: { get: identityGet },
}));
vi.mock('@runkora/server/agents-client', () => ({ agentsClient: () => ({ get: agentsGet }) }));

import { loadIntegration, loadIntegrationPeople, loadIntegrations } from './integrations-server';

const GITHUB = { name: 'github-example-org', provider: 'github', display_name: 'example-org' };
const AUTH = { Authorization: 'Bearer token' };

const member = (i: number) => ({
  id: `usr_${i}`,
  email: `person${i}@example.org`,
  display_name: `Person ${i}`,
  method: null,
});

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

describe('loadIntegrationPeople', () => {
  it('reads every page of members', async () => {
    const first = Array.from({ length: 100 }, (_, i) => member(i));
    const second = [member(100), member(101)];
    identityGet
      .mockResolvedValueOnce({ members: first, total: 102, linked: 7, page: 1, limit: 100 })
      .mockResolvedValueOnce({ members: second, total: 102, linked: 7, page: 2, limit: 100 });

    const people = await loadIntegrationPeople('token', 'github-example-org');

    expect(people.members).toHaveLength(102);
    expect(people.linked).toBe(7);
    expect(identityGet).toHaveBeenCalledTimes(2);
    expect(identityGet).toHaveBeenLastCalledWith(
      '/identity/integrations/github-example-org/members?limit=100&page=2',
      AUTH,
    );
  });

  it('throws the refusal of a caller who cannot read the tenant people', async () => {
    identityGet.mockRejectedValue(new ApiError(403, 'forbidden', 'forbidden'));

    await expect(loadIntegrationPeople('token', 'github-example-org')).rejects.toMatchObject({
      status: 403,
    });
  });
});
