import { expect, it } from 'vitest';
import { screen, fireEvent } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { PermissionLibrary } from './permission-library';

it('finds connection and tool permissions by integration and explains exact and family sources', () => {
  const scope = 'connection:repo:issues:read';
  const tool = 'mcp:tools:search:use';
  renderWithProviders(
    <PermissionLibrary
      scopes={[scope, tool, 'agents:read']}
      integrations={[
        {
          name: 'eng',
          display_name: 'Engineering',
          provider: 'github',
          connection: 'repo',
          mcp_server: 'tools',
        },
      ]}
      sources={[
        { kind: 'Grant', key: 'g1', name: 'g1', scopes: ['connection:repo:read'] },
        { kind: 'Role', key: 'reviewer', name: 'reviewer', scopes: [scope, tool] },
      ]}
    />,
  );
  const search = screen.getByRole('searchbox', { name: 'Search permissions' });
  fireEvent.change(search, { target: { value: 'github engineer' } });
  expect(screen.getByText('2 of 3 scopes')).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Integrations 2 scopes' }));
  expect(screen.getByText(scope)).toBeVisible();
  expect(screen.getByText(tool)).toBeVisible();
  expect(screen.getByText('Direct grant · g1, Role · reviewer')).toBeVisible();
  expect(screen.getByText('Role · reviewer')).toBeVisible();
  expect(screen.queryByRole('checkbox')).toBeNull();
  fireEvent.change(search, { target: { value: 'g1' } });
  expect(screen.getByText('1 of 3 scopes')).toBeVisible();
  fireEvent.change(search, { target: { value: 'not-found' } });
  expect(screen.getByText('No matching permissions.')).toBeVisible();
});
