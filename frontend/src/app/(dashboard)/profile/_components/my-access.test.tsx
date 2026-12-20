import { expect, it } from 'vitest';
import { screen, fireEvent } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { EXPLAIN, EXPLAIN_FAILED, EXPLAIN_EMPTY } from './profile-mock-data';
import { accessSummary } from './access-summary';
import { MyAccess } from './my-access';

it('attributes broader and narrower scopes without confusing a particular agent with all agents', () => {
  const data = {
    ...EXPLAIN_EMPTY,
    effective_scopes: ['agents:read', 'agents:runs:ci:write', 'tools:custom'],
    from_roles: [{ role: 'observer', scopes: ['agents:read'] }],
    from_grants: [{ grant_id: 'g1', scopes: ['agents:runs:ci:write'] }],
  };
  const rows = accessSummary(data, [{ scope: 'tools:custom', description: 'Use custom tools' }]);
  expect(rows.find((row) => row.scope === 'agents:types:read')).toMatchObject({
    coverage: 'Granted',
    sources: ['observer'],
  });
  expect(rows.find((row) => row.scope === 'agents:runs:write')).toMatchObject({
    coverage: 'Limited',
    sources: ['Direct grant'],
    matches: ['agents:runs:ci:write'],
  });
  expect(rows.find((row) => row.scope === 'agents:types:write')?.coverage).toBe('No match');
  expect(rows.find((row) => row.scope === 'tools:custom')?.label).toBe('Use custom tools');
});

it('lets the member inspect the precise source for each scope', () => {
  renderWithProviders(<MyAccess explain={{ ok: true, data: EXPLAIN }} />);
  fireEvent.mouseDown(screen.getByRole('tab', { name: 'Access sources' }));
  const grant = EXPLAIN.from_grants[0];
  expect(screen.getByText(grant.grant_id)).toBeVisible();
  expect(screen.getByText('Direct grant')).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Inspect ' + grant.grant_id + ', 3 scopes' }));
  fireEvent.change(screen.getByLabelText('Search scopes'), { target: { value: 'budgets' } });
  expect(screen.getByText('platform:budgets:read')).toBeVisible();
  expect(screen.getByText('1 of 3 scopes')).toBeVisible();
});

it('avoids invented denials if the breakdown is unavailable', () => {
  renderWithProviders(<MyAccess explain={EXPLAIN_FAILED} requestedScope="platform:roles:write" />, {
    scopes: ['agents:read'],
  });
  expect(screen.getByText('Could not load roles and grants. Try again.')).toBeVisible();
  expect(screen.getByText('platform:roles:write')).toBeVisible();
  expect(screen.getByText(/couldn’t check whether/)).toBeVisible();
  expect(screen.getByText(/Last known session/)).toBeVisible();
  expect(screen.queryByText('No match')).toBeNull();
});

it('finds a specific resource by source and displays all matching roles without edit controls', () => {
  renderWithProviders(<MyAccess explain={{ ok: true, data: EXPLAIN }} />);
  fireEvent.change(screen.getByRole('searchbox', { name: 'Search permissions' }), {
    target: { value: 'ci-bot agent-operator' },
  });
  fireEvent.click(screen.getByRole('button', { name: 'Agents 1 scope' }));
  expect(screen.getByText('agents:runs:ci-bot:write')).toBeVisible();
  expect(screen.getByText('Role · platform-admin, Role · agent-operator')).toBeVisible();
  expect(screen.queryByRole('checkbox')).toBeNull();
});

it('distinguishes partial, exact and unrelated requests from denied actions', () => {
  const data = { ...EXPLAIN_EMPTY, effective_scopes: ['agents:runs:ci:write'] };
  for (const [scope, result] of [
    ['agents:runs:write', 'Limited'],
    ['agents:runs:ci:write', 'Granted'],
    ['agents:runs:docs:write', 'No match'],
  ]) {
    const view = renderWithProviders(
      <MyAccess explain={{ ok: true, data }} requestedScope={scope} />,
    );
    expect(screen.getByText(result)).toBeVisible();
    view.unmount();
  }
});
