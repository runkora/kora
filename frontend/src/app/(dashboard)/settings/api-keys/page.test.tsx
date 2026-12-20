import { beforeEach, expect, it, vi } from 'vitest';

const { effective, directory } = vi.hoisted(() => ({ effective: vi.fn(), directory: vi.fn() }));
vi.mock('@runkora/server/session', () => ({
  getSession: async () => ({ accessToken: 'user-token', user: { email: 'user@example.test' } }),
  isSessionValid: () => true,
}));
vi.mock('@runkora/server/services/identity-server', () => ({
  listPATsFromIdentity: async () => ({ ok: true, tokens: [] }),
}));
vi.mock('../../policy/_services/policy-server', () => ({ fetchEffectiveScopes: effective }));
vi.mock('../../integrations/_services/integrations-server', () => ({
  loadIntegrationDirectory: directory,
}));
vi.mock('./_components/keys-tab', () => ({ KeysTab: () => null }));

import ApiKeysPage from './page';

const scopes = ['platform:integrations:read', 'connection:example:read'];

beforeEach(() => {
  directory.mockReset();
  effective.mockResolvedValue({ ok: true, data: { scopes } });
});

it('loads the integration directory only for readers with integration scopes to group', async () => {
  for (const scope of scopes) {
    effective.mockResolvedValueOnce({ ok: true, data: { scopes: [scope] } });
    expect((await ApiKeysPage()).props.effectiveScopes).toEqual([scope]);
  }
  expect(directory).not.toHaveBeenCalled();
});

it('passes only the display and ownership fields to the client', async () => {
  const integration = {
    name: 'example',
    provider: 'github',
    display_name: 'Org',
    connection: 'example',
    mcp_server: 'tools',
  };
  directory.mockResolvedValueOnce([{ ...integration, repository: 'example/repo', triggers: 12 }]);
  expect((await ApiKeysPage()).props.integrations).toEqual([integration]);
  expect(directory).toHaveBeenCalledWith('user-token');
});

it('keeps the permission picker available if the directory fails', async () => {
  directory.mockRejectedValueOnce(new Error('directory unavailable'));
  const result = await ApiKeysPage();
  expect(result.props.integrations).toBeUndefined();
  expect(result.props.effectiveScopes).toEqual(scopes);
});
