import { describe, expect, it, vi } from 'vitest';
import { fireEvent, screen } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';

vi.mock('next/navigation', () => ({ useRouter: () => ({ refresh: vi.fn(), push: vi.fn() }) }));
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

function renderTab(scopes = ['platform:grants:read', 'platform:grants:write']) {
  return renderWithProviders(
    <GrantsTab
      initialGrants={GRANTS}
      availableScopes={['agents:read', 'agents:write']}
      patAttribution={{}}
      userAttribution={{}}
      initialError={null}
      page={1}
      limit={50}
      total={GRANTS.length}
    />,
    { scopes },
  );
}

describe('GrantsTab', () => {
  it('offers delete on a person grant only', () => {
    renderTab();
    expect(screen.getAllByRole('button', { name: 'Delete grant' })).toHaveLength(1);
  });

  it('links agent, trigger and token grants to their owner', () => {
    renderTab();
    expect(screen.getByRole('link', { name: 'Open agent' })).toHaveAttribute(
      'href',
      '/agents/ci-bot',
    );
    expect(screen.getByRole('link', { name: 'Open triggers' })).toHaveAttribute(
      'href',
      '/triggers',
    );
    expect(screen.getByRole('link', { name: 'Open API keys' })).toHaveAttribute(
      'href',
      '/model-gateway/keys',
    );
  });

  it('labels the SERVICE type "Trigger" and finds it by that word', () => {
    renderTab();
    expect(screen.getAllByText('Trigger').length).toBeGreaterThan(0);
    expect(screen.queryByText('SERVICE')).toBeNull();
    fireEvent.change(screen.getByPlaceholderText('Search grants...'), {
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
    expect(screen.getByRole('link', { name: 'Open API keys' })).toHaveAttribute(
      'href',
      '/model-gateway/keys',
    );
    // The UUID-keyed agent grant and the unparseable trigger grant stay read-only without a link.
    expect(screen.getAllByText('Read-only').length).toBe(2);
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
        page={1}
        limit={50}
        total={1}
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

  it('opens the human-only wizard from Create Grant', () => {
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
      expect(screen.queryByPlaceholderText('Search users…')).toBeNull();
      fireEvent.click(screen.getByRole('checkbox', { name: 'Select agents:read' }));
      expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled();
      fireEvent.click(screen.getByRole('checkbox', { name: 'Select agents:write' }));
      fireEvent.click(screen.getByRole('button', { name: /continue/i }));
      expect(screen.getByText('Removed')).toBeVisible();
      expect(screen.getByText('Added')).toBeVisible();
      expect(action).not.toHaveBeenCalled();
      fireEvent.click(screen.getByRole('button', { name: 'Save' }));
      expect(action).toHaveBeenCalledWith('g1', ['agents:read'], ['agents:write']);
      expect(await screen.findByText('Grant has changed.')).toBeVisible();
      expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled();
    },
  );
});
