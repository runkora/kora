import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { TooltipProvider } from '@runkora/hades';

const createToken = vi.fn();
const updateTokenScopes = vi.fn();

vi.mock('../_actions/tokens', () => ({
  createToken: (...args: unknown[]) => createToken(...args),
  updateTokenScopes: (...args: unknown[]) => updateTokenScopes(...args),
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
  it('includes the MCP gateway once and keeps server and path rollups out of bulk selection', () => {
    const gate = 'mcp:invoke';
    const available = [
      gate,
      'mcp:kora:use',
      'mcp:kora:runs:use',
      'mcp:kora:runs:get:use',
      'mcp:kora:runs:list:use',
    ];
    render(
      <TooltipProvider>
        <ApiKeyWizard
          availableScopes={available}
          scopeOptions={available.map((scope) => ({
            scope,
            requires: scope === gate ? [] : [gate],
          }))}
          onClose={vi.fn()}
          onSaved={vi.fn()}
        />
      </TooltipProvider>,
    );
    fillName();
    next();
    const gateway = () => screen.getByRole('checkbox', { name: /Access the MCP gateway/ });
    toggle(/Use for 2 editable resources/);
    expect(gateway()).toBeChecked();
    expect(gateway()).toBeDisabled();
    expect(screen.getByRole('checkbox', { name: /Use · All tools on kora/ })).not.toBeChecked();
    expect(screen.getByRole('checkbox', { name: /Use · Runs · All tools/ })).not.toBeChecked();
    toggle(/Use · Runs \/ list/);
    expect(gateway()).toBeDisabled();
    toggle(/Use · Runs \/ get/);
    expect(gateway()).not.toBeChecked();
    expect(gateway()).toBeEnabled();
    toggle(/Use · All tools on kora/);
    expect(gateway()).toBeDisabled();
  });
  it('selects named models without granting future models or changing the gateway', () => {
    renderWizard([
      'inference:invoke',
      'inference:list',
      'inference:use',
      'inference:anthropic:use',
      'inference:anthropic:haiku:use',
      'inference:anthropic:sonnet:use',
    ]);
    fillName();
    next();
    toggle(/Use for 2 editable resources/);
    expect(screen.getByRole('checkbox', { name: /Use · All models/ })).not.toBeChecked();
    expect(
      screen.getByRole('checkbox', { name: /Use · Anthropic \/ All models/ }),
    ).not.toBeChecked();
    expect(screen.getByRole('checkbox', { name: /Invoke · Model gateway/ })).not.toBeChecked();
    expect(screen.getByRole('checkbox', { name: /Use · Anthropic \/ haiku/ })).toBeChecked();
  });
  it('shows tools and their required API access together and keeps bulk changes within an instance', async () => {
    const tool = 'mcp:tools:list_issues:use';
    const available = [
      issues,
      pulls,
      meta,
      tool,
      'connection:repo:read',
      'connection:second:issues:read',
    ];
    render(
      <TooltipProvider>
        <ApiKeyWizard
          availableScopes={available}
          integrations={[
            {
              name: 'hub',
              provider: 'github',
              display_name: 'Org',
              connection: 'repo',
              mcp_server: 'tools',
            },
            {
              name: 'other',
              provider: 'slack',
              display_name: 'Engineering',
              connection: 'second',
              mcp_server: '',
            },
          ]}
          scopeOptions={[
            { scope: tool, requires: [issues] },
            { scope: issues, requires: [meta] },
          ]}
          onClose={vi.fn()}
          onSaved={vi.fn()}
        />
      </TooltipProvider>,
    );
    fillName();
    next();
    toggle(/Use · List issues/);
    expect(screen.getByRole('checkbox', { name: /Read · Issues/ })).toBeDisabled();
    expect(screen.getByRole('checkbox', { name: /Read · Metadata/ })).toBeDisabled();
    expect(screen.getByRole('button', { name: /Integrations, 3 of 6 selected/ })).toBeVisible();
    click('Collapse all');
    expect(screen.getByRole('button', { name: /GitHub · Org, 3 of 5 selected/ })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    const search = screen.getByLabelText('Search permissions');
    fireEvent.change(search, { target: { value: 'engineering' } });
    expect(screen.getByRole('button', { name: /Slack · Engineering/ })).toHaveAttribute(
      'aria-expanded',
      'true',
    );
    expect(screen.getByRole('checkbox', { name: /Read · Issues/ })).not.toBeChecked();
    fireEvent.change(search, { target: { value: 'Org' } });
    toggle(/Read for 1 editable resource/);
    expect(screen.getByRole('checkbox', { name: /Read · All API resources/ })).not.toBeChecked();
    click('View selected');
    expect(screen.queryByRole('button', { name: /Slack · Engineering/ })).toBeNull();
    next();
    expect(screen.queryByText(meta)).toBeNull();
    click('Integrations 4 scopes, 2 required');
    expect(screen.getAllByText('Required by')).toHaveLength(2);
    expect(screen.getByText(meta)).toBeVisible();
    expect(screen.getAllByText(tool)).toHaveLength(3);
    createToken.mockResolvedValue({ ok: true, pat: PAT });
    fireEvent.click(createButton());
    await waitFor(() => expect(createToken).toHaveBeenCalled());
    expect(createToken.mock.calls[0][0].scopes).toEqual([tool, pulls]);
  });

  it('keeps selected counts and key details in the sidebar when switching groups', () => {
    renderWizard(['agents:types:release:read', 'skills:read']);
    fillName('Release tools');
    next();
    expect(screen.getByText('Expires in 90 days')).toBeVisible();
    expect(screen.getByText('Release tools')).toBeVisible();
    toggle(/View agent · Release/);
    click(/Skills, 0 of 1 selected/);
    toggle(/Read · Skills/);
    click(/Agents, 1 of 1 selected/);
    expect(screen.getByRole('checkbox', { name: /View agent · Release/ })).toBeChecked();
    expect(screen.getByRole('button', { name: /Skills, 1 of 1 selected/ })).toBeVisible();
  });
  it('locks both agent reads under Manage runs and retains independent selections', async () => {
    const view = 'agents:types:release:read';
    const read = 'agents:runs:release:read';
    const manage = 'agents:runs:release:write';
    const other = 'agents:types:other:read';
    render(
      <TooltipProvider>
        <ApiKeyWizard
          availableScopes={[view, read, manage, other]}
          scopeOptions={[
            { scope: read, requires: [view] },
            { scope: manage, requires: [read] },
          ]}
          onClose={vi.fn()}
          onSaved={vi.fn()}
        />
      </TooltipProvider>,
    );
    fillName();
    next();
    const viewBox = () => screen.getByRole('checkbox', { name: /View agent · Release/ });
    const readBox = () => screen.getByRole('checkbox', { name: /Read runs · Release/ });
    const management = /Manage runs · Release/;
    toggle(management);
    for (const box of [viewBox(), readBox()]) {
      expect(box).toBeChecked();
      expect(box).toBeDisabled();
    }
    expect(screen.getByRole('checkbox', { name: /View agent · Other/ })).not.toBeChecked();
    toggle(management);
    expect(viewBox()).not.toBeChecked();
    expect(readBox()).not.toBeChecked();
    fireEvent.click(readBox());
    expect(viewBox()).toBeDisabled();
    toggle(management);
    toggle(management);
    expect(readBox()).toBeEnabled();
    expect(readBox()).toBeChecked();
    expect(viewBox()).toBeDisabled();
    fireEvent.click(readBox());
    toggle(management);
    next();
    click('Agents 3 scopes, 2 required');
    expect(screen.getAllByText('Required by')).toHaveLength(2);
    createToken.mockResolvedValue({ ok: true, pat: PAT });
    fireEvent.click(createButton());
    await screen.findByText('API key created');
    expect(createToken.mock.calls[0][0].scopes).toEqual([manage]);
  });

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
  it('does not double count an independently selected requirement on review', () => {
    start();
    toggle(/Read · Issues/);
    click(/Why is .*metadata/);
    toggle(/Keep independently/);
    next();
    click('Integrations 2 scopes');
    expect(screen.getByText('Selected independently · Also required by')).toBeVisible();
    expect(screen.getByText(meta)).toBeVisible();
    expect(screen.getByText('0')).toBeVisible();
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
  it('clears only filtered editable cells and undoes the change as one step', () => {
    start();
    toggle(/Read · Issues/);
    const header = () => screen.getByRole('checkbox', { name: /Read for 2 editable resources/ });
    expect(header()).toBePartiallyChecked();
    fireEvent.click(header());
    expect(header()).toBeChecked();
    expect(screen.getByRole('checkbox', { name: /Read · Metadata/ })).toBeDisabled();
    fireEvent.click(header());
    expect(screen.getByRole('checkbox', { name: /Read · Metadata/ })).not.toBeChecked();
    click('Undo');
    fireEvent.change(screen.getByLabelText('Search permissions'), { target: { value: 'issues' } });
    expect(screen.queryByRole('checkbox', { name: /Read for/ })).toBeNull();
    toggle(/Read · Issues/);
    fireEvent.change(screen.getByLabelText('Search permissions'), { target: { value: '' } });
    expect(screen.getByRole('checkbox', { name: /Read · Pulls/ })).toBeChecked();
    expect(screen.getByRole('checkbox', { name: /Read · Metadata/ })).toBeDisabled();
  });
  it('retains hidden permissions when a filtered column is added or cleared', () => {
    renderWizard([
      'agents:runs:release-a:read',
      'agents:runs:release-b:read',
      'agents:runs:other:read',
    ]);
    fillName();
    next();
    toggle(/Read runs · Other/);
    fireEvent.change(screen.getByLabelText('Search permissions'), { target: { value: 'release' } });
    toggle(/Read runs for 2 editable agents/);
    toggle(/Read runs for 2 editable agents/);
    fireEvent.change(screen.getByLabelText('Search permissions'), { target: { value: '' } });
    expect(screen.getByRole('checkbox', { name: /Read runs · Other/ })).toBeChecked();
    expect(screen.getByRole('checkbox', { name: /Read runs · Release a/ })).not.toBeChecked();
  });
  const key = {
    id: 'original',
    revision: 'v1',
    name: 'Observer',
    scopes: [issues],
    expires_at: '2027-02-01',
    created_at: '2026-12-12',
    revoked_at: null,
  };
  it('copies permissions, offers suggestions separately, and removes a group', async () => {
    render(
      <TooltipProvider>
        <ApiKeyWizard
          availableScopes={[issues, pulls]}
          scopeOptions={[{ scope: issues, suggests: [pulls] }]}
          keys={[key]}
          onClose={vi.fn()}
          onSaved={vi.fn()}
        />
      </TooltipProvider>,
    );
    fillName();
    next();
    click('Copy from key');
    expect(screen.getByRole('button', { name: 'Add permissions' })).toBeDisabled();
    fireEvent.click(screen.getByRole('radio', { name: 'Observer' }));
    click('Add 1 scope');
    await waitFor(() =>
      expect(screen.getByRole('checkbox', { name: /Read · Issues/ })).toBeChecked(),
    );
    expect(screen.getByRole('checkbox', { name: /Read · Pulls/ })).not.toBeChecked();
    click(/Check suggestions/);
    toggle(/repo:pulls:read/);
    click('Add 1 scope');
    await waitFor(() =>
      expect(screen.getByRole('checkbox', { name: /Read · Pulls/ })).toBeChecked(),
    );
    click('Remove');
    click('Remove 2 scopes');
    await waitFor(() => expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled());
  });
  it('searches copy sources by scope and previews only new permissions without changing the key on cancel', async () => {
    render(
      <TooltipProvider>
        <ApiKeyWizard
          availableScopes={[issues, pulls]}
          keys={[
            key,
            { ...key, id: 'second', name: 'Reviewer', scopes: [issues, pulls, 'missing:read'] },
          ]}
          onClose={vi.fn()}
          onSaved={vi.fn()}
        />
      </TooltipProvider>,
    );
    fillName();
    next();
    toggle(/Read · Issues/);
    click('Copy from key');
    const search = screen.getByPlaceholderText('Search keys or scopes…');
    fireEvent.change(search, { target: { value: 'PULLS:READ' } });
    expect(screen.queryByRole('radio', { name: 'Observer' })).toBeNull();
    fireEvent.click(screen.getByRole('row', { name: 'Copy from Reviewer' }));
    expect(screen.getByRole('radio', { name: 'Reviewer' })).toBeChecked();
    expect(screen.getByText(/1 already selected/)).toBeVisible();
    expect(screen.getByText('missing:read')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Add 1 scope' })).toBeEnabled();
    fireEvent.change(search, { target: { value: 'observer' } });
    expect(screen.getByRole('radio', { name: 'Reviewer' })).toBeChecked();
    fireEvent.click(screen.getByRole('radio', { name: 'Observer' }));
    expect(screen.getByRole('button', { name: 'No new scopes' })).toBeDisabled();
    click('Cancel');
    await waitFor(() =>
      expect(screen.getByRole('checkbox', { name: /Read · Issues/ })).toBeChecked(),
    );
    expect(screen.getByRole('checkbox', { name: /Read · Pulls/ })).not.toBeChecked();
  });
  it('shows the exact edit diff before saving the revised permissions', async () => {
    updateTokenScopes.mockResolvedValue({ ok: true });
    render(
      <TooltipProvider>
        <ApiKeyWizard
          availableScopes={[issues, pulls]}
          editing={key}
          onClose={vi.fn()}
          onSaved={vi.fn()}
        />
      </TooltipProvider>,
    );
    toggle(/Read · Issues/);
    toggle(/Read · Pulls/);
    next();
    click(/Added 1/);
    click(/Removed 1/);
    expect(screen.getByText(issues)).toBeVisible();
    expect(screen.getByText(pulls)).toBeVisible();
    expect(updateTokenScopes).not.toHaveBeenCalled();
    click('Save permissions');
    await waitFor(() =>
      expect(updateTokenScopes).toHaveBeenCalledWith('original', [pulls], key.revision),
    );
  });
  it('explains why a protected dependency prevents review', () => {
    render(
      <TooltipProvider>
        <ApiKeyWizard
          availableScopes={[issues]}
          scopeOptions={[{ scope: issues, requiresUnavailable: true }]}
          onClose={vi.fn()}
          onSaved={vi.fn()}
        />
      </TooltipProvider>,
    );
    fillName();
    next();
    toggle(/Read · Issues/);
    expect(screen.getByText(/Remove these permissions because/)).toBeVisible();
    expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled();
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
    toggle(/View agent for 72 editable agents/);
    toggle(/Read runs for 72 editable agents/);
    expect(screen.getAllByRole('dialog')).toHaveLength(1);
    next();
    createToken.mockResolvedValue({ ok: true, pat: PAT });
    fireEvent.click(createButton());
    await screen.findByText('API key created');
    expect(createToken.mock.calls[0][0].scopes.sort()).toEqual(names.sort());
  });
});
