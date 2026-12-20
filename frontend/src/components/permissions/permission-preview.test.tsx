import { describe, expect, it } from 'vitest';
import { fireEvent, screen, within } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { PermissionPreview } from './permission-preview';

describe('PermissionPreview', () => {
  it('counts assigned actions independently and keeps retired scopes searchable', () => {
    const view = 'agents:types:first:read';
    const runs = 'agents:runs:second:read';
    renderWithProviders(
      <PermissionPreview
        name="Operations"
        scopes={[view, runs, view]}
        scopeOptions={[{ scope: view, requires: ['agents:types:second:read'] }]}
      />,
    );
    expect(screen.getByText('View agent (1) · Read runs (1)')).toBeVisible();
    const trigger = screen.getByRole('button', { name: 'Inspect Operations' });
    expect(trigger).toHaveTextContent('2 scopes');
    fireEvent.click(trigger);
    const panel = within(screen.getByRole('dialog', { name: 'Permissions for Operations' }));
    fireEvent.click(panel.getByRole('button', { name: 'Agents 2 scopes' }));
    expect(panel.getByText(view)).toBeVisible();
    expect(panel.getByText(runs)).toBeVisible();
    const search = panel.getByLabelText('Search scopes');
    fireEvent.change(search, { target: { value: ' SECOND ' } });
    expect(panel.getByText('1 of 2 scopes')).toBeVisible();
    expect(panel.queryByText(view)).toBeNull();
    expect(panel.getByText(runs)).toBeVisible();
    fireEvent.change(search, { target: { value: 'write' } });
    expect(panel.getByText('No matching scopes')).toBeVisible();
    fireEvent.click(trigger);
    fireEvent.click(trigger);
    expect(screen.getByLabelText('Search scopes')).toHaveValue('');
  });

  it('uses integration ownership from the builder when grouping API and MCP access', () => {
    renderWithProviders(
      <PermissionPreview
        name="Support"
        integrations={[
          {
            name: 'team',
            provider: 'github',
            display_name: 'Engineering',
            connection: 'repo',
            mcp_server: 'tools',
          },
        ]}
        scopes={['connection:repo:issues:read', 'mcp:tools:search:use']}
      />,
    );
    expect(screen.getByText('Integrations')).toBeVisible();
    expect(screen.getByText('GitHub · Engineering')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Inspect Support' })).toHaveTextContent('2 scopes');
  });
});
