import { describe, it, vi, expect } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import type { PAT } from '@runkora/shared/api';
import { KeysTab } from './keys-tab';
import { revokeToken, updateTokenScopes } from '../_actions/tokens';

const refresh = vi.fn();
vi.mock('next/navigation', () => ({ useRouter: () => ({ refresh }) }));
vi.mock('../_actions/tokens', () => ({
  createToken: vi.fn(),
  updateTokenScopes: vi.fn(),
  revokeToken: vi.fn(),
}));

const key: PAT = {
  id: 'key-1',
  revision: 'v2',
  name: 'laptop-cli',
  created_at: '2026-01-01',
  expires_at: '2099-01-01',
  revoked_at: null,
  scopes: ['agents:read'],
};
function show(keys: PAT[], effectiveScopes: string[] | null = ['agents:read', 'skills:read']) {
  renderWithProviders(
    <KeysTab
      email="user@example.com"
      tokens={{ ok: true, tokens: keys }}
      effectiveScopes={effectiveScopes}
      scopeOptions={[]}
    />,
  );
}
const button = (name: string | RegExp) => screen.getByRole('button', { name });

describe('Personal API keys', () => {
  it('offers a single creation action and distinguishes a failed list from a new account', () => {
    const { unmount } = renderWithProviders(
      <KeysTab
        email="user@example.com"
        tokens={{ ok: false, status: 502, message: 'upstream' }}
        effectiveScopes={[]}
        scopeOptions={[]}
      />,
    );
    expect(screen.getByText('Could not load API keys. Try again.')).toBeVisible();
    expect(screen.queryByText('No API keys yet')).toBeNull();
    unmount();
    show([]);
    expect(screen.getByText('No API keys yet')).toBeVisible();
    fireEvent.click(button('Create key'));
    expect(screen.getByLabelText(/^Name/)).toBeVisible();
  });
  it('points to My access when there are no assignable permissions', () => {
    show([], []);
    expect(screen.getByRole('link', { name: 'Review my access' })).toHaveAttribute(
      'href',
      '/settings/my-access',
    );
  });

  it('links to inference history explicitly and prevents editing expired or revoked keys', () => {
    show([
      key,
      { ...key, id: 'key-2', name: 'old', expires_at: '2000-01-01' },
      { ...key, id: 'key-3', name: 'retired', revoked_at: '2026-02-01' },
    ]);
    expect(
      screen.getByRole('link', { name: 'View inference logs for laptop-cli' }),
    ).toHaveAttribute('href', '/model-gateway/logs?key=key-1');
    expect(button('Edit permissions for old')).toBeDisabled();
    expect(button('Revoke key retired')).toBeDisabled();
    expect(button('Edit permissions for retired')).toBeDisabled();
    fireEvent.click(button('Edit permissions for laptop-cli'));
    expect(button(/continue/i)).toBeDisabled();
  });
  it('searches and inspects large keys by action and scope even without assignable permissions', () => {
    const scopes = Array.from({ length: 144 }, (_, i) => 'agents:runs:agent-' + i + ':read');
    show(
      [
        { ...key, scopes },
        { ...key, id: 'other', name: 'unrelated' },
      ],
      null,
    );
    fireEvent.change(screen.getByPlaceholderText('Search keys or scopes…'), {
      target: { value: 'Read runs' },
    });
    expect(screen.queryByText('unrelated')).toBeNull();
    expect(screen.queryByText(scopes[0])).toBeNull();
    fireEvent.click(button('Inspect laptop-cli, 144 scopes'));
    fireEvent.change(screen.getByLabelText('Search scopes'), { target: { value: 'agent-143' } });
    expect(screen.getByText('1 of 144 scopes')).toBeVisible();
    expect(screen.getByText(scopes[143])).toBeVisible();
  });

  it('blocks stale edits while allowing revocation for older list responses', () => {
    const legacy = { ...key };
    Reflect.deleteProperty(legacy, 'revision');
    show([legacy]);
    expect(button('Edit permissions for laptop-cli')).toBeDisabled();
    expect(button('Revoke key laptop-cli')).toBeEnabled();
    expect(screen.getByText(/Refresh the page to edit their permissions/)).toBeVisible();
  });
  it('reviews lost permissions and keeps narrower permissions covered by current access', async () => {
    vi.mocked(updateTokenScopes).mockResolvedValue({ ok: true });
    show([{ ...key, scopes: ['agents:types:read', 'events:read'] }]);
    fireEvent.click(button('Edit permissions for laptop-cli'));
    expect(screen.getByText(/You can no longer grant/)).toBeVisible();
    fireEvent.click(button(/continue/i));
    expect(screen.getByText('Removed')).toBeVisible();
    expect(screen.getByText('After saving')).toBeVisible();
    fireEvent.click(button('Save permissions'));
    await waitFor(() =>
      expect(updateTokenScopes).toHaveBeenCalledWith(key.id, ['agents:types:read'], key.revision),
    );
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(screen.queryByText('Copy this key now.')).toBeNull();
  });
  it('keeps revocation available when permissions fail to load, with confirmation and retry', async () => {
    vi.mocked(revokeToken).mockRejectedValueOnce(new Error()).mockResolvedValueOnce({ ok: true });
    show([key], null);
    expect(screen.queryByRole('link', { name: 'Review my access' })).toBeNull();
    expect(button('Create key')).toBeDisabled();
    expect(button('Edit permissions for laptop-cli')).toBeDisabled();
    fireEvent.click(button('Revoke key laptop-cli'));
    fireEvent.click(button('Cancel'));
    expect(revokeToken).not.toHaveBeenCalled();
    fireEvent.click(button('Revoke key laptop-cli'));
    fireEvent.click(button('Revoke key'));
    expect(await screen.findByText(/Could not revoke/)).toBeVisible();
    fireEvent.click(button('Revoke key'));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(revokeToken).toHaveBeenCalledWith(key.id);
  });
});

it('uses only available permissions from another key and gives the copy a fresh name and expiry', async () => {
  show([{ ...key, scopes: ['agents:read', 'events:read'] }]);
  fireEvent.click(button('Use laptop-cli as starting point'));
  expect(screen.getByLabelText(/^Name/)).toHaveValue('laptop-cli copy');
  expect(screen.getByLabelText(/Expires in/)).toHaveValue(90);
  fireEvent.click(button(/continue/i));
  expect(screen.getByText(/no longer available/)).toBeVisible();
  expect(screen.getByRole('checkbox')).toBeChecked();
  expect(button('Undo')).toBeDisabled();
});
