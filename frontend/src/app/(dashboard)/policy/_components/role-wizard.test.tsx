import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { TooltipProvider } from '@runkora/hades';

const createRoleAction = vi.fn();
const upsertRoleAction = vi.fn();

vi.mock('../_actions/roles', () => ({
  createRoleAction: (...args: unknown[]) => createRoleAction(...args),
  upsertRoleAction: (...args: unknown[]) => upsertRoleAction(...args),
}));

import type { RoleEntry } from '../_types';
import { MAX_ROLE_DESCRIPTION_LENGTH, RoleWizard } from './role-wizard';

const SCOPES = ['agents:read', 'agents:write'];

function renderWizard(
  props: {
    scopesError?: string;
    existing?: string[];
    role?: RoleEntry;
    viewerScopes?: string[];
  } = {},
) {
  const onClose = vi.fn();
  const onSaved = vi.fn();
  render(
    <TooltipProvider>
      <RoleWizard
        role={props.role}
        viewerScopes={props.viewerScopes}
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
const fillDescription = (value: string) =>
  fireEvent.change(screen.getByLabelText('Description'), { target: { value } });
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
  beforeEach(() => {
    createRoleAction.mockReset();
    upsertRoleAction.mockReset();
  });

  const role: RoleEntry = {
    id: 'r1',
    role: 'engineer',
    tenant_id: 't',
    created_at: '',
    description: 'Original',
    scopes: ['agents:read', 'agents:read'],
    budget: { limit_usd: 25, reset_cadence: 'monthly' },
  };

  it('accepts Unicode code points up to the limit, trims and resets the description after creation', async () => {
    createRoleAction.mockResolvedValue({ ok: true });
    renderWizard();
    fillName();
    const description = '🪐'.repeat(MAX_ROLE_DESCRIPTION_LENGTH);
    fillDescription(description + 'a');
    expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled();
    expect(
      screen.getByText(
        `Use ${MAX_ROLE_DESCRIPTION_LENGTH} characters or fewer for the description.`,
      ),
    ).toBeVisible();
    fillDescription('first\u2028second');
    expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled();
    expect(screen.getByText(/single line/)).toBeVisible();
    fillDescription('  ' + description + ' ');
    next();
    pickScope();
    next();
    expect(screen.getByText(description)).toBeVisible();
    fireEvent.click(createButton());
    await screen.findByText('Role created');
    expect(createRoleAction).toHaveBeenCalledWith({
      role: 'ml-engineer',
      scopes: [SCOPES[0]],
      description,
    });
    fireEvent.click(screen.getByRole('button', { name: /create another/i }));
    expect(screen.getByLabelText('Description')).toHaveValue('');
  });

  it.each([
    ['  Incident response  ', 'Incident response'],
    ['  ', ''],
  ])(
    'updates only the description for %j and preserves the exact existing mapping',
    async (value, description) => {
      upsertRoleAction.mockResolvedValue({ ok: true });
      renderWizard({ role, scopesError: 'No vocabulary.' });
      const field = screen.getByLabelText('Role name');
      expect(field).toHaveValue('engineer');
      expect(field).toHaveAttribute('readonly');
      expect(screen.getByLabelText('Description')).toHaveValue('Original');
      fillDescription(value);
      next();
      next();
      expect(screen.getByText(description || 'Removed')).toBeVisible();
      expect(screen.queryByText('Added')).toBeNull();
      fireEvent.click(screen.getByRole('button', { name: 'Save changes' }));
      await screen.findByText('Role updated');
      expect(upsertRoleAction).toHaveBeenCalledWith({
        role: 'engineer',
        description,
        expected_id: role.id,
        expected_scopes: role.scopes,
        expected_description: 'Original',
        scopes: role.scopes,
      });
    },
  );

  it('allows a description change after policy prunes the last scope', async () => {
    upsertRoleAction.mockResolvedValue({ ok: true });
    renderWizard({ role: { ...role, scopes: [] } });
    fillDescription('On call');
    next();
    next();
    fireEvent.click(screen.getByRole('button', { name: 'Save changes' }));
    await screen.findByText('Role updated');
    expect(upsertRoleAction).toHaveBeenCalledWith(
      expect.objectContaining({ scopes: [], expected_scopes: [], description: 'On call' }),
    );
  });

  it('rejects a whitespace-only change and lets the reviewer return to Details', () => {
    renderWizard({ role });
    fillDescription('  Original  ');
    next();
    expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled();
    fireEvent.click(screen.getByRole('checkbox', { name: 'Write · All agents' }));
    next();
    fireEvent.click(screen.getAllByRole('button', { name: 'Edit' })[0]!);
    expect(screen.getByLabelText('Description')).toHaveValue('  Original  ');
    expect(screen.getByLabelText('Role name')).toHaveAttribute('readonly');
  });

  it('retains the caller scope ceiling when the description also changes', () => {
    renderWizard({ role, viewerScopes: [] });
    fillDescription('New');
    next();
    expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled();
    expect(screen.getByText(/Saving a description checks every permission/)).toBeVisible();
    expect(upsertRoleAction).not.toHaveBeenCalled();
  });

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
  next();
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
