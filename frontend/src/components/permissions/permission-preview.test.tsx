import { describe, expect, it } from 'vitest';
import { fireEvent, screen, within } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { assignmentGroups, PermissionPreview, permissionMatches } from './permission-preview';

describe('PermissionPreview', () => {
  it('counts assigned actions independently and keeps retired scopes searchable', () => {
    const view = 'agents:types:first:read';
    const runs = 'agents:runs:second:read';
    renderWithProviders(
      <PermissionPreview
        name="Operations"
        scopes={[view, runs, view]}
        groups={assignmentGroups(
          [{ scopes: [view, runs] }],
          [{ scope: view, requires: ['agents:types:second:read'] }],
        )}
      />,
    );
    expect(screen.getByText('View agent (1) · Read runs (1)')).toBeVisible();
    const trigger = screen.getByRole('button', { name: 'Inspect Operations, 2 scopes' });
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
    fireEvent.change(search, { target: { value: 'Read runs' } });
    expect(panel.getByText('1 of 2 scopes')).toBeVisible();
    expect(panel.getByText(runs)).toBeVisible();
    fireEvent.change(search, { target: { value: 'write' } });
    expect(panel.getByText('No matching scopes')).toBeVisible();
    fireEvent.click(trigger);
    fireEvent.click(trigger);
    expect(screen.getByLabelText('Search scopes')).toHaveValue('');
  });

  it('keeps the builder label for broad access without showing unassigned scopes', () => {
    const scopes = ['trigger:fire'];
    const vocabulary = ['trigger:fire', 'triggers:read', 'agents:read'].map((scope) => ({ scope }));
    const groups = assignmentGroups([{ scopes }], vocabulary);
    renderWithProviders(<PermissionPreview name="Support" groups={groups} scopes={scopes} />);
    expect(screen.getByText('Fire all manual triggers')).toBeVisible();
    expect(screen.queryByText('Agents')).toBeNull();
    expect(screen.getByRole('button', { name: 'Inspect Support, 1 scope' })).toHaveTextContent(
      '1 scope',
    );
  });

  it('uses the builder’s integration ownership and disambiguates equal display names', () => {
    const scopes = ['connection:repo:issues:read', 'mcp:tools:search:use'];
    const vocabulary = [...scopes, 'mcp:other:search:use'].map((scope) => ({ scope }));
    const groups = assignmentGroups([{ scopes }], vocabulary, [
      {
        name: 'team',
        provider: 'github',
        display_name: 'Engineering',
        connection: 'repo',
        mcp_server: 'tools',
      },
      {
        name: 'second',
        provider: 'github',
        display_name: 'Engineering',
        connection: '',
        mcp_server: 'other',
      },
    ]);
    expect(permissionMatches(groups, scopes, 'Integrations')).toBe(true);
    expect(permissionMatches(groups, scopes, 'engineering (team)')).toBe(true);
    expect(permissionMatches(groups, scopes, 'connection:repo:issues:read')).toBe(true);
    expect(permissionMatches(groups, scopes, 'Engineering (second)')).toBe(false);
    renderWithProviders(<PermissionPreview name="Support" groups={groups} scopes={scopes} />);
    expect(screen.getByText('Integrations')).toBeVisible();
    expect(screen.getByText('GitHub · Engineering (team)')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Inspect Support, 2 scopes' })).toHaveTextContent(
      '2 scopes',
    );
  });
});
