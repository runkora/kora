import { describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, within } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';

vi.mock('next/navigation', () => ({ useRouter: () => ({ refresh: vi.fn(), push: vi.fn() }) }));
vi.mock('../_actions/roles', () => ({ upsertRoleAction: vi.fn(), deleteRoleAction: vi.fn() }));

import { upsertRoleAction } from '../_actions/roles';
import { RolesTab } from './roles-tab';
import type { RoleEntry } from '../_types/api';

const ROLES: RoleEntry[] = [
  {
    id: 'r1',
    tenant_id: 't',
    role: 'platform-admin',
    scopes: ['platform:read'],
    created_at: '',
    reserved: true,
  },
  { id: 'r2', tenant_id: 't', role: 'engineer', scopes: ['agents:types:read'], created_at: '' },
];

function renderRoles(scopes: string[]) {
  return renderWithProviders(
    <RolesTab initialRoles={ROLES} availableScopes={[]} initialError={null} />,
    { scopes },
  );
}

describe('RolesTab permissions', () => {
  it('shows write controls disabled with a hint to a read-only caller', () => {
    renderRoles(['platform:roles:read']);
    expect(screen.getByRole('button', { name: /^create role$/i })).toBeDisabled();
    expect(screen.getByLabelText("You don't have permission to create roles.")).toBeTruthy();
    for (const edit of screen.getAllByRole('button', { name: 'Edit role' })) {
      expect(edit).toBeDisabled();
    }
  });

  it('enables write controls for a roles writer', () => {
    renderRoles(['platform:roles:read', 'platform:roles:write']);
    expect(screen.getByRole('button', { name: /^create role$/i })).toBeEnabled();
    for (const edit of screen.getAllByRole('button', { name: 'Edit role' })) {
      expect(edit).toBeEnabled();
    }
  });

  it('omits spend limits on an access-only update, preserving the current limit', async () => {
    const role = { ...ROLES[1]!, budget: { limit_usd: 25, reset_cadence: 'monthly' as const } };
    vi.mocked(upsertRoleAction).mockResolvedValueOnce({ ok: true, data: role });
    renderWithProviders(
      <RolesTab
        initialRoles={[role]}
        availableScopes={[...role.scopes, 'agents:read']}
        initialError={null}
      />,
      { scopes: ['platform:roles:read', 'platform:roles:write'] },
    );
    fireEvent.click(screen.getByRole('button', { name: 'Edit role' }));
    expect(screen.queryByText(/budget|spend limit/i)).toBeNull();
    expect(screen.getByLabelText(/Role name/)).toHaveAttribute('readonly');
    fireEvent.click(screen.getByRole('button', { name: /continue/i }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'Read · All agents' }));
    fireEvent.click(screen.getByRole('button', { name: /continue/i }));
    expect(screen.getByText('Added')).toBeVisible();
    expect(upsertRoleAction).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Save changes' }));
    expect(upsertRoleAction).toHaveBeenCalledWith({
      role: role.role,
      expected_id: role.id,
      expected_scopes: role.scopes,
      expected_description: '',
      scopes: [...role.scopes, 'agents:read'],
    });
    expect(await screen.findByText('Role updated')).toBeVisible();
  });

  it('never offers edit on the reserved role', () => {
    renderRoles(['platform:roles:read', 'platform:roles:write']);
    expect(screen.getAllByRole('button', { name: 'Edit role' })).toHaveLength(1);
  });
});

describe('RolesTab managed in git', () => {
  const WRITER = ['platform:roles:read', 'platform:roles:write'];

  it('marks a declared role and offers it no edit or delete', () => {
    renderWithProviders(
      <RolesTab
        initialRoles={[...ROLES, { ...ROLES[1]!, id: 'r3', role: 'ops', source: 'crd' }]}
        availableScopes={[]}
        initialError={null}
      />,
      { scopes: WRITER },
    );
    expect(screen.getByText('Managed in git')).toBeTruthy();
    expect(screen.getAllByRole('button', { name: 'Edit role' })).toHaveLength(1);
    expect(screen.getAllByRole('button', { name: 'Delete role' })).toHaveLength(1);
  });

  it('keeps event history available for a declared role without offering edits', () => {
    renderWithProviders(
      <RolesTab
        initialRoles={[{ ...ROLES[1]!, role: 'ops', source: 'crd' }]}
        availableScopes={[]}
        initialError={null}
      />,
      { scopes: [...WRITER, 'events:read'] },
    );
    fireEvent.click(screen.getByRole('button', { name: 'List view' }));
    const row = within(screen.getByRole('row', { name: /ops/ }));
    expect(row.getByRole('link', { name: 'Find events for ops' })).toHaveAttribute(
      'href',
      '/events?tab=policy&subject=roles%2Fops',
    );
    expect(row.queryByRole('button', { name: 'Edit role' })).toBeNull();
    expect(row.queryByRole('button', { name: 'Delete role' })).toBeNull();
  });

  it('hides create, edit and delete in a locked tenant and says why', () => {
    renderWithProviders(
      <RolesTab initialRoles={ROLES} availableScopes={[]} initialError={null} />,
      { scopes: WRITER, apiAuthoring: false },
    );
    expect(screen.queryByRole('button', { name: /^create role$/i })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Edit role' })).toBeNull();
    expect(screen.getByText(/Roles in this tenant are managed in git/)).toBeTruthy();
  });
});

describe('RolesTab without the scope vocabulary', () => {
  const vocabError = 'You do not have access to the scope vocabulary.';

  it('keeps roles visible and limits the editor when the vocabulary is unavailable', () => {
    renderWithProviders(
      <RolesTab
        initialRoles={ROLES}
        availableScopes={[]}
        scopesError={vocabError}
        initialError={null}
      />,
      { scopes: ['platform:roles:read', 'platform:roles:write'] },
    );
    expect(screen.getByText(vocabError)).toBeVisible();
    expect(screen.getByRole('button', { name: 'Create role' })).toBeDisabled();
    fireEvent.click(screen.getByRole('button', { name: 'Edit role' }));
    fireEvent.click(screen.getByRole('button', { name: /continue/i }));
    const dialog = screen.getByRole('dialog');
    expect(
      within(dialog).getByText(
        `${vocabError} Only the role's current scopes are listed. Required access may be missing from the preview.`,
      ),
    ).toBeTruthy();
    expect(within(dialog).getByRole('checkbox', { name: 'Read · Types' })).toBeChecked();
  });
});

describe('Role summaries', () => {
  it.each(['cards', 'list'])(
    'finds a role by description and inspects its permissions in %s',
    async (view) => {
      const description = 'For incident triage.';
      renderWithProviders(
        <RolesTab
          initialRoles={[ROLES[0]!, { ...ROLES[1]!, description }]}
          availableScopes={[]}
          initialError={null}
        />,
        { scopes: ['platform:roles:read'] },
      );
      if (view === 'list') fireEvent.click(screen.getByRole('button', { name: 'List view' }));
      fireEvent.change(screen.getByPlaceholderText('Search roles or scopes…'), {
        target: { value: 'TRIAGE' },
      });
      expect(screen.queryByText('platform-admin')).toBeNull();
      expect(screen.getByText(description)).toBeVisible();
      fireEvent.click(screen.getByRole('button', { name: 'Inspect engineer, 1 scope' }));
      expect(await screen.findByRole('searchbox', { name: 'Search scopes' })).toBeVisible();
      expect(screen.getAllByText(description)).toHaveLength(2);
    },
  );
});

it('shows one recovery state on a failed role request', () => {
  renderWithProviders(
    <RolesTab initialRoles={[]} availableScopes={[]} initialError="Could not load roles." />,
  );
  expect(screen.getByRole('button', { name: 'Retry' })).toBeVisible();
  expect(screen.queryByText(/No roles yet|Create role/)).toBeNull();
});

it('keeps the action label search when switching role views', () => {
  renderWithProviders(
    <RolesTab
      initialRoles={[
        ...ROLES,
        { ...ROLES[1]!, id: 'observer', role: 'observer', scopes: ['agents:runs:bot:read'] },
      ]}
      availableScopes={[]}
      initialError={null}
    />,
  );
  fireEvent.change(screen.getByPlaceholderText('Search roles or scopes…'), {
    target: { value: 'Read runs' },
  });
  expect(screen.getByText('observer')).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'List view' }));
  expect(screen.getByPlaceholderText('Search roles or scopes…')).toHaveValue('Read runs');
  expect(screen.getByText('observer')).toBeVisible();
  expect(screen.queryByText('platform-admin')).toBeNull();
});

it('retains the scope filter in cards and lets the reviewer clear it', async () => {
  renderRoles(['platform:roles:read']);
  fireEvent.click(screen.getByRole('button', { name: 'List view' }));
  fireEvent.click(screen.getByRole('button', { name: 'Filter' }));
  fireEvent.click(await screen.findByRole('button', { name: 'agents:types:read' }));
  fireEvent.click(screen.getByRole('button', { name: 'Card view' }));
  expect(screen.queryByText('platform-admin')).toBeNull();
  expect(screen.getByText('engineer')).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Clear scope filter' }));
  expect(screen.getByText('platform-admin')).toBeVisible();
});
