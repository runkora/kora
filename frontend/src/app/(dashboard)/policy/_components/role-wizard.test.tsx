import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { TooltipProvider } from '@runkora/hades';

const createRoleAction = vi.fn();

vi.mock('../_actions/roles', () => ({
  createRoleAction: (...args: unknown[]) => createRoleAction(...args),
}));

import { RoleWizard } from './role-wizard';

const SCOPES = ['agents:read', 'agents:write'];

function renderWizard(props: { scopesError?: string; existing?: string[] } = {}) {
  const onClose = vi.fn();
  const onSaved = vi.fn();
  render(
    <TooltipProvider>
      <RoleWizard
        availableScopes={SCOPES}
        scopesError={props.scopesError ?? null}
        existingRoleNames={props.existing ?? ['engineer']}
        onClose={onClose}
        onSaved={onSaved}
      />
    </TooltipProvider>,
  );
  return { onClose, onSaved };
}

const next = () => fireEvent.click(screen.getByRole('button', { name: /continue/i }));
const fillName = (value = 'ml-engineer') =>
  fireEvent.change(screen.getByLabelText(/Role name/), { target: { value } });
const pickScope = () =>
  fireEvent.click(screen.getByRole('checkbox', { name: 'Read · All agents' }));
const createButton = () => screen.getByRole('button', { name: 'Create role' });

/** Fills a name and a scope, then lands on review. */
function toReview() {
  fillName();
  next();
  pickScope();
  next();
}

describe('RoleWizard', () => {
  beforeEach(() => createRoleAction.mockReset());

  it('holds Continue until the role has a name', () => {
    renderWizard();
    expect(screen.getByText('Name the role before you continue.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled();
    fillName('   ');
    expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled();
    fillName();
    expect(screen.getByRole('button', { name: /continue/i })).toBeEnabled();
  });

  it('refuses a name that matches an existing role exactly, ignoring surrounding spaces', () => {
    renderWizard();
    fillName(' engineer ');
    expect(
      screen.getByText('A role named "engineer" already exists. Choose a different name.'),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled();
  });

  it('allows a name that differs only by case, since role names are case-sensitive', () => {
    renderWizard();
    fillName('Engineer');
    expect(screen.queryByText(/already exists/)).toBeNull();
    expect(screen.getByRole('button', { name: /continue/i })).toBeEnabled();
  });

  it('shows the action refusal when the name was taken after the list loaded', async () => {
    createRoleAction.mockResolvedValue({
      ok: false,
      status: 409,
      message: 'A role named "ml-engineer" already exists.',
    });
    const { onSaved } = renderWizard();
    toReview();
    fireEvent.click(createButton());
    expect(
      await screen.findByText('A role named "ml-engineer" already exists.'),
    ).toBeInTheDocument();
    expect(onSaved).not.toHaveBeenCalled();
  });

  it('requires a scope, then creates the role with no budget', async () => {
    createRoleAction.mockResolvedValue({ ok: true, data: {} });
    const { onSaved } = renderWizard();
    fillName();
    next();
    expect(
      screen.getByText('Choose at least one permission before you continue.'),
    ).toBeInTheDocument();
    pickScope();
    next(); // review
    expect(screen.queryByText(/budget|spend limit/i)).toBeNull();
    fireEvent.click(createButton());
    await waitFor(() => expect(createRoleAction).toHaveBeenCalledTimes(1));
    expect(createRoleAction).toHaveBeenCalledWith({
      role: 'ml-engineer',
      scopes: [SCOPES[0]],
    });
    expect(await screen.findByText('Role created')).toBeInTheDocument();
    expect(onSaved).toHaveBeenCalledTimes(1);
  });

  it('cannot choose scopes when the vocabulary failed to load', () => {
    renderWizard({ scopesError: 'No access to the vocabulary.' });
    fillName();
    next();
    expect(screen.getByText('No access to the vocabulary.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled();
  });

  it('keeps the wizard on review with the server message when creation fails', async () => {
    createRoleAction.mockResolvedValue({ ok: false, status: 403, message: 'Forbidden role' });
    const { onSaved } = renderWizard();
    toReview();
    fireEvent.click(createButton());
    expect(await screen.findByText('Forbidden role')).toBeInTheDocument();
    expect(createButton()).toBeEnabled();
    expect(onSaved).not.toHaveBeenCalled();
  });

  it('shows a retryable error when the action throws', async () => {
    createRoleAction.mockRejectedValueOnce(new Error('network down'));
    renderWizard();
    toReview();
    fireEvent.click(createButton());
    expect(await screen.findByText(/Could not create the role/)).toBeInTheDocument();
    expect(createButton()).toBeEnabled();
  });

  it('resets for another role and closes from Done', async () => {
    createRoleAction.mockResolvedValue({ ok: true, data: {} });
    const { onClose } = renderWizard();
    toReview();
    fireEvent.click(createButton());
    await screen.findByText('Role created');
    fireEvent.click(screen.getByRole('button', { name: /create another/i }));
    expect(screen.getByLabelText(/Role name/)).toHaveValue('');
    fireEvent.click(screen.getByRole('button', { name: 'Close Create role' }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});

it('locks requirements, supports undo, and submits only the explicit role permission', async () => {
  const action = 'connection:github:issues:read';
  const required = 'connection:github:metadata:read';
  createRoleAction.mockResolvedValue({ ok: true });
  render(
    <TooltipProvider>
      <RoleWizard
        availableScopes={[action, required]}
        scopeOptions={[{ scope: action, requires: [required] }, { scope: required }]}
        existingRoleNames={[]}
        onClose={vi.fn()}
        onSaved={vi.fn()}
      />
    </TooltipProvider>,
  );
  fillName('reviewer');
  next();
  const select = () => fireEvent.click(screen.getByRole('checkbox', { name: 'Read · Issues' }));
  select();
  expect(screen.getByRole('checkbox', { name: /Metadata, required by/ })).toBeDisabled();
  expect(screen.queryByText('Copy from key')).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Undo' }));
  expect(screen.getByRole('checkbox', { name: 'Read · Metadata' })).not.toBeChecked();
  select();
  next();
  fireEvent.click(screen.getByRole('button', { name: 'Integrations 2 scopes, 1 required' }));
  expect(screen.getByText('Required by')).toBeVisible();
  fireEvent.click(createButton());
  await screen.findByText('Role created');
  expect(createRoleAction).toHaveBeenCalledWith({ role: 'reviewer', scopes: [action] });
});

it('keeps inaccessible existing choices removable and prevents reassigning them', () => {
  render(
    <TooltipProvider>
      <RoleWizard
        availableScopes={SCOPES}
        viewerScopes={['agents:read']}
        role={{
          id: 'r1',
          tenant_id: 't',
          role: 'ops',
          scopes: ['agents:write', 'agents:write'],
          created_at: '',
        }}
        existingRoleNames={[]}
        onClose={vi.fn()}
        onSaved={vi.fn()}
      />
    </TooltipProvider>,
  );
  const write = screen.getByRole('checkbox', { name: 'Write · All agents' });
  const nextStep = screen.getByRole('button', { name: /continue/i });
  expect(screen.getByText(/You can only assign/)).toBeVisible();
  expect(screen.queryByText('-1')).toBeNull();
  pickScope();
  expect(nextStep).toBeDisabled();
  fireEvent.click(write);
  expect(write).toBeDisabled();
  expect(nextStep).toBeEnabled();
});
