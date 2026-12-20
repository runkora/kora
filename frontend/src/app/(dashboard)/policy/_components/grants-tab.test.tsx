import { describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, within } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';

vi.mock('next/navigation', () => ({
  useSearchParams: () => new URLSearchParams(),
  useRouter: () => ({ refresh: vi.fn(), push: vi.fn() }),
}));
vi.mock('../_actions/grants', () => ({
  createGrantAction: vi.fn(),
  updateGrantScopesAction: vi.fn(),
  deleteGrantAction: vi.fn(),
  searchUsersAction: vi.fn(() => Promise.resolve({ ok: true, data: [] })),
}));

import { updateGrantScopesAction } from '../_actions/grants';
import { GrantsTab } from './grants-tab';
import type { Grant } from '../_types';

const grant = (
  id: string,
  principal_type: Grant['principal_type'],
  principal_id: string,
): Grant => ({
  id,
  tenant_id: 't',
  principal_type,
  principal_id,
  scopes: ['agents:read'],
  created_at: '2026-10-01T00:00:00Z',
});

const GRANTS: Grant[] = [
  grant('g1', 'HUMAN', 'usr_1'),
  grant('g2', 'AGENT', 'spiffe://runkora.test/tenant/acme/agent/ci-bot'),
  grant('g3', 'SERVICE', 'trigger:abc'),
  grant('g6', 'SERVICE', 'svc-1'),
  grant('g4', 'PAT', 'pat_1'),
  grant('g5', 'AGENT', 'a3f1c9e2-5b7d-4c1a-9e60-2d8b4f7a1c35'),
];

function renderTab(
  scopes = ['platform:grants:read', 'platform:grants:write', 'identity:users:read'],
) {
  return renderWithProviders(
    <GrantsTab
      initialGrants={GRANTS}
      availableScopes={['agents:read', 'agents:write']}
      patAttribution={{}}
      userAttribution={{}}
      initialError={null}
      limit={50}
    />,
    { scopes },
  );
}

describe('GrantsTab', () => {
  it('offers delete on a person grant only', () => {
    renderTab();
    expect(screen.getAllByRole('button', { name: 'Delete grant' })).toHaveLength(1);
  });

  it('links agent and trigger grants and keeps unattributed tokens read-only', () => {
    renderTab();
    expect(screen.getByRole('link', { name: 'Open agent' })).toHaveAttribute(
      'href',
      '/agents/ci-bot',
    );
    expect(screen.getByRole('link', { name: 'Open triggers' })).toHaveAttribute(
      'href',
      '/triggers',
    );
    expect(screen.queryByRole('link', { name: 'Your API keys' })).toBeNull();
  });

  it('labels the SERVICE type "Trigger" and finds it by that word', () => {
    renderTab();
    expect(screen.getAllByText('Trigger').length).toBeGreaterThan(0);
    expect(screen.queryByText('SERVICE')).toBeNull();
    fireEvent.change(screen.getByPlaceholderText('Search grants…'), {
      target: { value: 'trigger' },
    });
    // svc-1 has no "trigger" in its ID, so only the type label can match it.
    expect(screen.getByText('svc-1')).toBeInTheDocument();
    expect(screen.queryByText('usr_1')).toBeNull();
  });

  it('in the list view offers delete on a person grant only, with owner links beside the rest', () => {
    renderTab();
    fireEvent.click(screen.getByRole('button', { name: 'List view' }));
    expect(screen.getAllByRole('button', { name: 'Delete grant' })).toHaveLength(1);
    expect(screen.getByRole('link', { name: 'Open agent' })).toHaveAttribute(
      'href',
      '/agents/ci-bot',
    );
    expect(screen.getByRole('link', { name: 'Open triggers' })).toHaveAttribute(
      'href',
      '/triggers',
    );
    expect(screen.queryByRole('link', { name: 'Your API keys' })).toBeNull();
    // The unattributed token, UUID agent and unparseable trigger have no owner link.
    expect(screen.getAllByText('Read-only').length).toBe(3);
  });

  it('names a source grant and opens the Integration that owns its source', () => {
    const principal = 'trigger-source:6f1c2d';
    renderWithProviders(
      <GrantsTab
        initialGrants={[grant('g7', 'SERVICE', principal)]}
        availableScopes={['agents:read', 'agents:write']}
        patAttribution={{}}
        userAttribution={{}}
        sourceAttribution={{
          [principal]: { name: 'slack-example-org', integration: 'slack-example-org' },
        }}
        initialError={null}
        limit={50}
      />,
      { scopes: ['platform:grants:read'] },
    );
    expect(screen.getByText('slack-example-org')).toBeInTheDocument();
    expect(screen.getByText(principal)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Open integration' })).toHaveAttribute(
      'href',
      '/integrations/slack-example-org',
    );
  });

  it('opens the human-only wizard from Create grant', () => {
    renderTab();
    fireEvent.click(screen.getByRole('button', { name: /create grant/i }));
    expect(screen.getByRole('dialog')).toBeInTheDocument();
    expect(screen.queryByRole('radio', { name: /agent|trigger|service|pat/i })).toBeNull();
    expect(screen.queryByRole('combobox')).toBeNull();
  });
});

describe('Editing direct grants', () => {
  it('only enables editing for writers and only on people', () => {
    renderTab(['platform:grants:read']);
    expect(screen.getByRole('button', { name: 'Edit grant' })).toBeDisabled();
  });
  it.each(['cards', 'list'])(
    'reviews changes from %s without changing the owner or sending a budget',
    async (view) => {
      const action = vi.mocked(updateGrantScopesAction);
      action
        .mockReset()
        .mockResolvedValueOnce({ ok: false, status: 409, message: 'Grant has changed.' });
      renderTab();
      if (view === 'list') fireEvent.click(screen.getByRole('button', { name: 'List view' }));
      fireEvent.click(screen.getByRole('button', { name: 'Edit grant' }));
      expect(screen.queryByPlaceholderText('Search people…')).toBeNull();
      fireEvent.click(screen.getByRole('checkbox', { name: 'Read · All agents' }));
      expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled();
      fireEvent.click(screen.getByRole('checkbox', { name: 'Write · All agents' }));
      fireEvent.click(screen.getByRole('button', { name: /continue/i }));
      expect(screen.getByText('Removed')).toBeVisible();
      expect(screen.getByText('Added')).toBeVisible();
      expect(action).not.toHaveBeenCalled();
      fireEvent.click(screen.getByRole('button', { name: 'Save permissions' }));
      expect(action).toHaveBeenCalledWith('g1', ['agents:read'], ['agents:write']);
      expect(await screen.findByText('Grant has changed.')).toBeVisible();
      expect(screen.getByRole('button', { name: 'Save permissions' })).toBeEnabled();
    },
  );
});

describe('Grant summaries', () => {
  it.each(['cards', 'list'])(
    'keeps API key owner details and inspects grouped permissions in %s',
    async (view) => {
      renderWithProviders(
        <GrantsTab
          initialGrants={[grant('g1', 'PAT', 'key1')]}
          availableScopes={[]}
          patAttribution={{
            key1: {
              pat_name: 'release-monitor',
              owner: { id: 'owner', display_name: 'Maya Chen', email: 'maya@example.test' },
            },
          }}
          userAttribution={{}}
          limit={50}
          initialError={null}
        />,
        { scopes: ['platform:grants:read'] },
      );
      if (view === 'list') fireEvent.click(screen.getByRole('button', { name: 'List view' }));
      expect(screen.getByText('Maya Chen · maya@example.test')).toBeVisible();
      fireEvent.click(screen.getByRole('button', { name: 'Inspect release-monitor, 1 scope' }));
      expect(await screen.findByRole('searchbox', { name: 'Search scopes' })).toBeVisible();
      expect(screen.queryByText('Principal ID')).toBeNull();
    },
  );
});

describe('Reviewing direct grants', () => {
  it('requires the directory only for choosing a new recipient', () => {
    renderTab(['platform:grants:read', 'platform:grants:write']);
    expect(screen.getByRole('button', { name: 'Create grant' })).toBeDisabled();
    expect(screen.getByText(/requires directory access/)).toBeVisible();
    expect(screen.getByRole('button', { name: 'Edit grant' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Delete grant' })).toBeEnabled();
  });

  it('does not claim an empty collection when a read fails', () => {
    renderWithProviders(
      <GrantsTab
        initialGrants={[]}
        availableScopes={[]}
        patAttribution={{}}
        userAttribution={{}}
        initialError="Could not load grants."
        limit={50}
      />,
    );
    expect(screen.getByRole('button', { name: 'Retry' })).toBeVisible();
    expect(screen.queryByText(/No grants yet|0 of 0|Create grant/)).toBeNull();
  });

  it('finds later recipients and keeps search and type between views', () => {
    renderWithProviders(
      <GrantsTab
        initialGrants={[
          grant('1', 'SERVICE', 'abc-other'),
          grant('2', 'HUMAN', 'abc-person'),
          grant('3', 'HUMAN', 'xyz'),
        ]}
        availableScopes={[]}
        patAttribution={{}}
        userAttribution={{}}
        initialError={null}
        limit={1}
      />,
    );
    expect(screen.queryByText('abc-person')).toBeNull();
    fireEvent.change(screen.getByPlaceholderText('Search grants…'), { target: { value: 'abc' } });
    fireEvent.click(screen.getByRole('button', { name: /People/ }));
    fireEvent.click(screen.getByRole('button', { name: 'List view' }));
    expect(screen.getByPlaceholderText('Search grants…')).toHaveValue('abc');
    expect(screen.getByRole('row', { name: 'View details for abc-person' })).toBeVisible();
    expect(screen.queryByText('abc-other')).toBeNull();
    expect(screen.queryByText('xyz')).toBeNull();
  });

  it('shows the named recipient and the impact of deleting a budgeted grant', async () => {
    const target = {
      ...grant('1', 'HUMAN', 'user-id'),
      scopes: ['agents:runs:bot:read'],
      budget: { limit_usd: 20, reset_cadence: 'monthly' as const },
    };
    renderWithProviders(
      <GrantsTab
        initialGrants={[target]}
        availableScopes={[]}
        patAttribution={{}}
        userAttribution={{
          'user-id': { id: 'user-id', display_name: 'Maya Chen', email: 'maya@example.test' },
        }}
        initialError={null}
        limit={50}
      />,
      { scopes: ['platform:grants:read', 'platform:grants:write'] },
    );
    fireEvent.click(screen.getByRole('button', { name: 'Delete grant' }));
    const dialog = within(screen.getByRole('dialog'));
    expect(dialog.getByText('Maya Chen')).toBeVisible();
    expect(dialog.getByText('maya@example.test')).toBeVisible();
    expect(dialog.getByText(/attached inference limit/)).toBeVisible();
    expect(dialog.getByRole('button', { name: 'Delete grant' })).toBeVisible();
    expect(dialog.queryByText(target.scopes[0]!)).toBeNull();
    fireEvent.click(dialog.getByRole('button', { name: 'Inspect Maya Chen, 1 scope' }));
    expect(await screen.findByRole('searchbox', { name: 'Search scopes' })).toBeVisible();
  });
});

it('offers details for a read-only card and never calls a filtered list empty', () => {
  renderWithProviders(
    <GrantsTab
      initialGrants={[grant('g1', 'SERVICE', 'trigger:abc')]}
      availableScopes={[]}
      patAttribution={{}}
      userAttribution={{}}
      initialError={null}
      limit={50}
    />,
  );
  fireEvent.click(screen.getByRole('button', { name: 'View details for trigger:abc' }));
  expect(screen.getByRole('button', { name: 'Copy principal ID' })).toBeVisible();
  expect(screen.getByText('Grant ID · g1')).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Close' }));
  fireEvent.click(screen.getByRole('button', { name: 'List view' }));
  fireEvent.click(screen.getByRole('button', { name: /People/ }));
  expect(screen.getByText('No grants match your filters.')).toBeVisible();
  expect(screen.queryByText(/No grants yet/)).toBeNull();
});

it('matches the People category by its full name only', () => {
  renderTab();
  const search = screen.getByPlaceholderText('Search grants…');
  fireEvent.change(search, { target: { value: 'people' } });
  expect(screen.getByText('usr_1')).toBeVisible();
  fireEvent.change(search, { target: { value: 'pl' } });
  expect(screen.queryByText('usr_1')).toBeNull();
});
