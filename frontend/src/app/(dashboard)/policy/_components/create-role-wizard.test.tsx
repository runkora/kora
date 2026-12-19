import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { TooltipProvider } from '@runkora/hades';

const createRoleAction = vi.fn();

vi.mock('../_actions/roles', () => ({
  createRoleAction: (...args: unknown[]) => createRoleAction(...args),
}));

import { CreateRoleWizard } from './create-role-wizard';

const SCOPES = ['agents:read', 'agents:write'];

function renderWizard(props: { scopesError?: string; existing?: string[] } = {}) {
  const onClose = vi.fn();
  const onCreated = vi.fn();
  render(
    <TooltipProvider>
      <CreateRoleWizard
        availableScopes={SCOPES}
        scopesError={props.scopesError ?? null}
        existingRoleNames={props.existing ?? ['engineer']}
        onClose={onClose}
        onCreated={onCreated}
      />
    </TooltipProvider>,
  );
  return { onClose, onCreated };
}

const next = () => fireEvent.click(screen.getByRole('button', { name: /continue/i }));
const fillName = (value = 'ml-engineer') =>
  fireEvent.change(screen.getByLabelText(/Role name/), { target: { value } });
const pickScope = () => fireEvent.click(screen.getAllByRole('checkbox')[0]!);
const createButton = () => screen.getByRole('button', { name: 'Create role' });

/** Fills a name and a scope, then lands on review. */
function toReview() {
  fillName();
  next();
  pickScope();
  next();
}

describe('CreateRoleWizard', () => {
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
    const { onCreated } = renderWizard();
    toReview();
    fireEvent.click(createButton());
    expect(
      await screen.findByText('A role named "ml-engineer" already exists.'),
    ).toBeInTheDocument();
    expect(onCreated).not.toHaveBeenCalled();
  });

  it('requires a scope, then creates the role with no budget', async () => {
    createRoleAction.mockResolvedValue({ ok: true, data: {} });
    const { onCreated } = renderWizard();
    fillName();
    next();
    expect(screen.getByText('Choose at least one scope before you continue.')).toBeInTheDocument();
    pickScope();
    next(); // review
    expect(screen.queryByText(/budget|spend limit/i)).toBeNull();
    fireEvent.click(createButton());
    await waitFor(() => expect(createRoleAction).toHaveBeenCalledTimes(1));
    expect(createRoleAction).toHaveBeenCalledWith({
      role: 'ml-engineer',
      scopes: SCOPES,
    });
    expect(await screen.findByText('Role created')).toBeInTheDocument();
    expect(onCreated).toHaveBeenCalledTimes(1);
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
    const { onCreated } = renderWizard();
    toReview();
    fireEvent.click(createButton());
    expect(await screen.findByText('Forbidden role')).toBeInTheDocument();
    expect(createButton()).toBeEnabled();
    expect(onCreated).not.toHaveBeenCalled();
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
