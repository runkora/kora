import { expect, it, vi } from 'vitest';
import { screen, fireEvent } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { BudgetsShell } from './budgets-shell';

vi.mock('../../../policy/_actions/grants', () => ({ updateGrantBudgetAction: vi.fn() }));
vi.mock('../../../policy/_actions/roles', () => ({ updateRoleBudgetAction: vi.fn() }));
vi.mock('../../../policy/_actions/tenant-budget', () => ({}));
vi.mock('next/navigation', () => ({
  useRouter: () => ({ refresh: vi.fn() }),
  useSearchParams: () => new URLSearchParams(),
}));

it('keeps a failed principal read separate from an empty month and the cap editor', () => {
  renderWithProviders(
    <BudgetsShell
      principals={null}
      roles={[]}
      grants={[]}
      identities={{}}
      initialError="Spending data could not be loaded."
    />,
    { scopes: ['platform:budgets:write'] },
  );
  expect(screen.getByText('Spending data could not be loaded.')).toBeVisible();
  expect(screen.queryByText(/No budget activity|Set cap|\$0/)).toBeNull();
  expect(screen.getByRole('tab', { name: 'Role budgets' })).toBeEnabled();
});

it('explains the expired session on every tab, including a grant budget bookmark', async () => {
  const message = 'Session expired. Please sign in again.';
  renderWithProviders(
    <BudgetsShell
      principals={null}
      roles={[]}
      grants={[]}
      identities={{}}
      initialError={message}
      rolesError={message}
      grantsError={message}
      openGrants
    />,
  );
  expect(screen.getByText('Grant budgets unavailable')).toBeVisible();
  for (const label of ['Role budgets', 'Principals', 'Grant budgets']) {
    const tab = screen.getByRole('tab', { name: label });
    fireEvent.mouseDown(tab, { button: 0 });
    expect(tab).toHaveAttribute('aria-selected', 'true');
    expect(await screen.findByText(message)).toBeVisible();
    expect(
      screen.queryByText(/No roles configured|No grants configured|No budget activity/),
    ).toBeNull();
  }
});
