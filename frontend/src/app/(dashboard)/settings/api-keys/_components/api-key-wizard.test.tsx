import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { TooltipProvider } from '@runkora/hades';

const createToken = vi.fn();

vi.mock('../_actions/tokens', () => ({
  createToken: (...args: unknown[]) => createToken(...args),
}));

import { ApiKeyWizard } from './api-key-wizard';

const SCOPES = ['agents:read', 'agents:write'];

const PAT = {
  id: 'pat_1',
  name: 'CI key',
  token: 'kora_pat_secret',
  scopes: SCOPES,
  expires_at: null,
};

function renderWizard(availableScopes = SCOPES) {
  const onClose = vi.fn();
  const onSaved = vi.fn();
  render(
    <TooltipProvider>
      <ApiKeyWizard availableScopes={availableScopes} onClose={onClose} onSaved={onSaved} />
    </TooltipProvider>,
  );
  return { onClose, onSaved };
}

const next = () => fireEvent.click(screen.getByRole('button', { name: /continue/i }));
const nameInput = () => screen.getByLabelText(/^Name/);
const expiryInput = () => screen.getByLabelText(/Expires in/);
const pickScope = () => screen.getAllByRole('checkbox').forEach((cell) => fireEvent.click(cell));
const createButton = () => screen.getByRole('button', { name: 'Create key' });

function fillName(value = 'CI key') {
  fireEvent.change(nameInput(), { target: { value } });
}

describe('ApiKeyWizard', () => {
  beforeEach(() => createToken.mockReset());

  it('holds Continue until the key has a name', () => {
    renderWizard();
    expect(screen.getByText('Name the key before you continue.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled();
    fillName('   ');
    expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled();
    fillName();
    expect(screen.getByRole('button', { name: /continue/i })).toBeEnabled();
  });

  it.each(['0', '366', '1.5'])('rejects an expiry of %s days', (value) => {
    renderWizard();
    fillName();
    fireEvent.change(expiryInput(), { target: { value } });
    expect(screen.getByText('Expiry must be between 1 and 365 days.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled();
  });

  it('requires a permission, then creates the key and shows it once', async () => {
    createToken.mockResolvedValue({ ok: true, pat: PAT });
    const { onSaved } = renderWizard();
    fillName();
    next();
    expect(
      screen.getByText('Choose at least one permission before you continue.'),
    ).toBeInTheDocument();
    pickScope();
    next();
    fireEvent.click(createButton());
    await waitFor(() => expect(createToken).toHaveBeenCalledTimes(1));
    expect(createToken).toHaveBeenCalledWith({
      name: 'CI key',
      expires_in_days: 90,
      scopes: SCOPES,
    });
    expect(await screen.findByText('API key created')).toBeInTheDocument();
    expect(screen.getByText('Copy this key now.')).toBeInTheDocument();
    expect(screen.getByText('Never expires')).toBeInTheDocument();
    expect(onSaved).toHaveBeenCalledTimes(1);
  });

  it('sends no expiry when the field is cleared', async () => {
    createToken.mockResolvedValue({ ok: true, pat: PAT });
    renderWizard();
    fillName();
    fireEvent.change(expiryInput(), { target: { value: '' } });
    next();
    pickScope();
    next();
    fireEvent.click(createButton());
    await waitFor(() => expect(createToken).toHaveBeenCalled());
    expect(createToken.mock.calls[0]![0].expires_in_days).toBeUndefined();
  });

  it('keeps the wizard on review with the server message when creation fails', async () => {
    createToken.mockResolvedValue({ ok: false, status: 403, message: 'Scope exceeds access' });
    const { onSaved } = renderWizard();
    fillName();
    next();
    pickScope();
    next();
    fireEvent.click(createButton());
    expect(await screen.findByText('Scope exceeds access')).toBeInTheDocument();
    expect(createButton()).toBeEnabled();
    expect(onSaved).not.toHaveBeenCalled();
  });

  it('shows a retryable error when the request throws', async () => {
    createToken.mockRejectedValueOnce(new Error('network'));
    renderWizard();
    fillName();
    next();
    pickScope();
    next();
    fireEvent.click(createButton());
    expect(
      await screen.findByText('Could not create the key. Check your connection and try again.'),
    ).toBeInTheDocument();
  });

  it('resets for another key and closes from Done', async () => {
    createToken.mockResolvedValue({ ok: true, pat: PAT });
    const { onClose } = renderWizard();
    fillName();
    next();
    pickScope();
    next();
    fireEvent.click(createButton());
    await screen.findByText('API key created');

    fireEvent.click(screen.getByRole('button', { name: /create another/i }));
    expect(nameInput()).toHaveValue('');
    expect(expiryInput()).toHaveValue(90);

    fillName('Second');
    next();
    pickScope();
    next();
    createToken.mockResolvedValue({ ok: true, pat: { ...PAT, token: 'second' } });
    fireEvent.click(createButton());
    await screen.findByText('API key created');
    fireEvent.click(screen.getByRole('button', { name: /done, i've copied it/i }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('explains when the account has no scopes to give', () => {
    renderWizard([]);
    fillName();
    next();
    expect(screen.getByText(/No scopes available/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled();
  });
});

describe('Compose key permissions', () => {
  const click = (name: string | RegExp) => fireEvent.click(screen.getByRole('button', { name }));
  const toggle = (name: RegExp) => fireEvent.click(screen.getByRole('checkbox', { name }));
  const meta = 'connection:repo:metadata:read';
  const issues = 'connection:repo:issues:read';
  const pulls = 'connection:repo:pulls:read';
  function start() {
    const available = [issues, pulls, meta];
    render(
      <TooltipProvider>
        <ApiKeyWizard
          availableScopes={available}
          scopeOptions={available.map((scope) => ({
            scope,
            requires: scope === meta ? [] : [meta],
          }))}
          onClose={vi.fn()}
          onSaved={vi.fn()}
        />
      </TooltipProvider>,
    );
    fillName();
    next();
  }
  beforeEach(() => createToken.mockReset());
  it('locks shared requirements until the last reason is gone and submits only explicit permissions', async () => {
    start();
    toggle(/Read · Issues/);
    toggle(/Read · Pulls/);
    const metadata = () => screen.getByRole('checkbox', { name: /Read · Metadata/ });
    expect(metadata()).toBeChecked();
    expect(metadata()).toBeDisabled();
    toggle(/Read · Issues/);
    expect(metadata()).toBeDisabled();
    toggle(/Read · Pulls/);
    expect(metadata()).not.toBeChecked();
    click('Undo');
    expect(metadata()).toBeDisabled();
    next();
    createToken.mockResolvedValue({ ok: true, pat: PAT });
    fireEvent.click(createButton());
    await screen.findByText('API key created');
    expect(createToken.mock.calls[0][0].scopes).toEqual([pulls]);
  });
  it('keeps a pinned requirement when its last dependent goes away', () => {
    start();
    toggle(/Read · Issues/);
    click(/Why is .*metadata/);
    toggle(/Keep independently/);
    toggle(/Read · Issues/);
    expect(screen.getByRole('checkbox', { name: /Read · Metadata/ })).toBeEnabled();
    expect(screen.getByRole('checkbox', { name: /Read · Metadata/ })).toBeChecked();
  });
  it('previews paste duplicates, rejects unknown entries and restores a filtered selection', async () => {
    start();
    toggle(/Read · Issues/);
    click('Paste scopes');
    fireEvent.change(screen.getByLabelText('Scope names'), {
      target: { value: [issues, pulls, pulls, 'missing:read'].join(', ') },
    });
    expect(screen.getByText(/1 already selected/)).toHaveTextContent('1 repeated');
    expect(screen.getByText('missing:read')).toBeInTheDocument();
    click('Add 1 scope');
    await waitFor(() =>
      expect(screen.getByRole('checkbox', { name: /Read · Pulls/ })).toBeChecked(),
    );
    click('View selected');
    fireEvent.change(screen.getByLabelText('Search permissions'), { target: { value: 'issues' } });
    expect(screen.queryByRole('checkbox', { name: /Read · Pulls/ })).toBeNull();
    click('View selected');
    expect(screen.getByRole('checkbox', { name: /Read · Pulls/ })).toBeChecked();
  });
  it('applies both actions to 72 matching resources and creates a key with 144 scopes', async () => {
    const targets = Array.from({ length: 72 }, (_, i) => 'worker-' + i);
    const names = targets.flatMap((t) => [
      'agents:types:' + t + ':read',
      'agents:runs:' + t + ':read',
    ]);
    renderWizard([...names, 'agents:runs:other:read', 'agents:runs:read']);
    fillName();
    next();
    fireEvent.change(screen.getByLabelText('Search permissions'), { target: { value: 'worker' } });
    click('Apply to 72 rows');
    toggle(/View agent · \+72/);
    toggle(/Read runs · \+72/);
    click('Add 144 scopes');
    await waitFor(() => expect(screen.queryByText('Key access after applying')).toBeNull());
    next();
    createToken.mockResolvedValue({ ok: true, pat: PAT });
    fireEvent.click(createButton());
    await screen.findByText('API key created');
    expect(createToken.mock.calls[0][0].scopes.sort()).toEqual(names.sort());
  });
});
