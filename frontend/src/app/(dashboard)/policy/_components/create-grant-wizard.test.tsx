import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { TooltipProvider } from '@runkora/hades';

const createGrantAction = vi.fn();

vi.mock('../_actions/grants', () => ({
  createGrantAction: (...args: unknown[]) => createGrantAction(...args),
  searchUsersAction: () =>
    Promise.resolve({
      ok: true,
      data: [{ id: 'usr_1', email: 'maya@example.com', display_name: 'Maya Chen' }],
    }),
}));

import { CreateGrantWizard } from './create-grant-wizard';

const SCOPES = ['agents:read', 'agents:write'];

function renderWizard() {
  const onClose = vi.fn();
  const onCreated = vi.fn();
  const ui = (
    <TooltipProvider>
      <CreateGrantWizard availableScopes={SCOPES} onClose={onClose} onCreated={onCreated} />
    </TooltipProvider>
  );
  const view = render(ui);
  return { onClose, onCreated, ...view };
}

const next = () => fireEvent.click(screen.getByRole('button', { name: /continue/i }));

async function pickUser() {
  fireEvent.click(await screen.findByRole('radio', { name: /Maya Chen/ }));
}

const pickScope = () => fireEvent.click(screen.getAllByRole('checkbox')[0]!);
const createButton = () => screen.getByRole('button', { name: 'Create grant' });

/** Fills user and a scope, then lands on review. */
async function toReview() {
  await pickUser();
  next();
  pickScope();
  next();
}

describe('CreateGrantWizard', () => {
  beforeEach(() => createGrantAction.mockReset());

  it('offers no principal type and holds Continue until a user is chosen', async () => {
    renderWizard();
    expect(screen.queryByRole('radio', { name: /agent|trigger|service|pat/i })).toBeNull();
    expect(screen.queryByRole('combobox')).toBeNull();
    expect(screen.getByText('Choose a user before you continue.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled();
    await pickUser();
    expect(screen.getByRole('button', { name: /continue/i })).toBeEnabled();
  });

  it('requires a scope, then creates a HUMAN grant with no budget', async () => {
    createGrantAction.mockResolvedValue({ ok: true, data: {} });
    const { onCreated } = renderWizard();
    await pickUser();
    next();
    expect(screen.getByText('Choose at least one scope before you continue.')).toBeInTheDocument();
    pickScope();
    next(); // review
    expect(screen.queryByText(/budget|spend limit/i)).toBeNull();
    fireEvent.click(createButton());
    await waitFor(() => expect(createGrantAction).toHaveBeenCalledTimes(1));
    expect(createGrantAction).toHaveBeenCalledWith({
      principal_type: 'HUMAN',
      principal_id: 'usr_1',
      scopes: SCOPES,
    });
    expect(await screen.findByText('Grant created')).toBeInTheDocument();
    expect(onCreated).toHaveBeenCalledTimes(1);
  });

  it('keeps the wizard open on review and shows the error when the create fails', async () => {
    createGrantAction.mockResolvedValue({ ok: false, status: 403, message: 'forbidden' });
    const { onCreated } = renderWizard();
    await toReview();
    fireEvent.click(createButton());
    expect(await screen.findByText('forbidden')).toBeInTheDocument();
    expect(onCreated).not.toHaveBeenCalled();
  });

  it('shows an error and stays usable when the action throws', async () => {
    createGrantAction.mockRejectedValueOnce(new Error('network down'));
    const { onClose, onCreated } = renderWizard();
    await toReview();
    fireEvent.click(createButton());
    expect(await screen.findByText(/Could not create the grant/)).toBeInTheDocument();
    expect(onCreated).not.toHaveBeenCalled();
    // submitting is cleared: Create is enabled again and the wizard closes.
    expect(createButton()).toBeEnabled();
    fireEvent.click(screen.getByRole('button', { name: 'Close Create grant' }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('disables Create again after jumping back and emptying the scopes', async () => {
    renderWizard();
    await toReview();
    expect(createButton()).toBeEnabled();
    fireEvent.click(screen.getAllByRole('button', { name: 'Edit' })[1]!); // the scopes card
    pickScope(); // unchecks the only selection
    expect(screen.getByText('Choose at least one scope before you continue.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /continue/i })).toBeDisabled();
  });

  it('resets every field on Create another', async () => {
    createGrantAction.mockResolvedValue({ ok: true, data: {} });
    renderWizard();
    await toReview();
    fireEvent.click(createButton());
    fireEvent.click(await screen.findByRole('button', { name: /create another/i }));

    expect(screen.getByText('Choose a user before you continue.')).toBeInTheDocument();
    await pickUser();
    next();
    expect(screen.getByText('Choose at least one scope before you continue.')).toBeInTheDocument();
    pickScope();
    next();
    fireEvent.click(createButton());
    await waitFor(() => expect(createGrantAction).toHaveBeenCalledTimes(2));
  });

  it('starts clean when it is closed and opened again', async () => {
    const first = renderWizard();
    await toReview();
    first.unmount();
    renderWizard();
    expect(screen.getByText('Choose a user before you continue.')).toBeInTheDocument();
  });

  describe('hint banner', () => {
    // The Hades Wizard shows its hint as an alert that is mounted only while there is one.
    const banner = () => screen.queryByRole('alert');

    it('shows the user hint until a user is chosen', async () => {
      renderWizard();
      expect(banner()).toHaveTextContent('Choose a user before you continue.');
      await pickUser();
      expect(banner()).toBeNull();
    });

    it('shows the scope hint until a scope is chosen', async () => {
      renderWizard();
      await pickUser();
      next();
      expect(banner()).toHaveTextContent('Choose at least one scope before you continue.');
      pickScope();
      expect(banner()).toBeNull();
    });

    it('shows no banner on review or on the success screen', async () => {
      createGrantAction.mockResolvedValue({ ok: true, data: {} });
      renderWizard();
      await toReview();
      expect(banner()).toBeNull();
      fireEvent.click(createButton());
      await screen.findByText('Grant created');
      expect(banner()).toBeNull();
    });
  });
});
