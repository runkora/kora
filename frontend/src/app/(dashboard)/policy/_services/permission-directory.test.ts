import { beforeEach, expect, it, vi } from 'vitest';
import { permissionDirectory } from './permission-directory';

const directory = vi.hoisted(() => vi.fn());
vi.mock('../../integrations/_services/integrations-server', () => ({
  loadIntegrationDirectory: directory,
}));

const reader = ['platform:integrations:read'];

beforeEach(() => {
  directory.mockReset();
});

it('does not use tenant vocabulary as proof that the viewer can read integrations', async () => {
  expect(
    await permissionDirectory('token', [...reader, 'connection:org:read'], []),
  ).toBeUndefined();
  expect(directory).not.toHaveBeenCalled();
});

it('skips the directory for unrelated permissions', async () => {
  expect(await permissionDirectory('token', ['agents:read'], reader)).toBeUndefined();
  expect(directory).not.toHaveBeenCalled();
});

it('returns only grouping fields for integration readers', async () => {
  const fields = {
    name: 'org',
    display_name: 'Engineering',
    provider: 'github',
    connection: 'repo',
    mcp_server: 'tools',
  };
  directory.mockResolvedValue([{ ...fields, repository: 'org/repo', triggers: 2 }]);
  expect(await permissionDirectory('token', ['mcp:tools:search:use'], reader)).toEqual([fields]);
  expect(directory).toHaveBeenCalledWith('token');
});

it('falls back to scope names if the directory fails', async () => {
  directory.mockRejectedValue(new Error('offline'));
  expect(await permissionDirectory('token', ['connection:repo:read'], reader)).toBeUndefined();
  expect(directory).toHaveBeenCalledOnce();
});
