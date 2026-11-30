import { beforeEach, describe, expect, it, vi } from 'vitest';

const client = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), delete: vi.fn() }));

vi.mock('@runkora/server/client', async () => ({
  ApiError: (await import('@runkora/server/api-error')).ApiError,
  koraClient: client,
}));

import {
  completeIntegrationLink,
  listIntegrationLinks,
  removeIntegrationLink,
  startIntegrationLink,
} from './integration-links-server';

const AUTH = { Authorization: 'Bearer token' };

beforeEach(() => vi.clearAllMocks());

describe('integration links', () => {
  it('lists the caller links', async () => {
    const links = [{ integration: 'slack-engineering', provider: 'slack', state: 'none' }];
    client.get.mockResolvedValue({ links });

    expect(await listIntegrationLinks('token')).toEqual(links);
    expect(client.get).toHaveBeenCalledWith('/identity/integration-links', AUTH);
  });

  it('starts a link that returns to the profile', async () => {
    client.post.mockResolvedValue({ authorize_url: 'https://github.com/login/oauth/authorize?x' });

    expect(await startIntegrationLink('token', 'github-example-org')).toBe(
      'https://github.com/login/oauth/authorize?x',
    );
    expect(client.post).toHaveBeenCalledWith(
      '/identity/integration-links/github-example-org/start',
      { return_to: '/profile' },
      AUTH,
    );
  });

  it('refuses a start answer with no sign-in URL', async () => {
    client.post.mockResolvedValue({});

    await expect(startIntegrationLink('token', 'github-example-org')).rejects.toMatchObject({
      status: 502,
    });
  });

  it('completes a link with the code and state', async () => {
    const link = { integration: 'github-example-org', return_to: '/profile' };
    client.post.mockResolvedValue(link);

    expect(await completeIntegrationLink('token', 'abc', 'xyz')).toEqual(link);
    expect(client.post).toHaveBeenCalledWith(
      '/identity/integration-links/callback',
      { code: 'abc', state: 'xyz' },
      AUTH,
    );
  });

  it('removes a link', async () => {
    client.delete.mockResolvedValue(undefined);

    await removeIntegrationLink('token', 'github-example-org');
    expect(client.delete).toHaveBeenCalledWith(
      '/identity/integration-links/github-example-org',
      AUTH,
    );
  });
});
