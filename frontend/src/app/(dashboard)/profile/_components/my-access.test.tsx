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
  expect(screen.getByText(EXPLAIN.from_grants[0].grant_id)).toBeVisible();
});

it('avoids invented denials if the breakdown is unavailable', () => {
  renderWithProviders(<MyAccess explain={EXPLAIN_FAILED} />, { scopes: ['agents:read'] });
  expect(screen.getByText('Could not load roles and grants. Try again.')).toBeVisible();
  expect(screen.getByText(/Last known session/)).toBeVisible();
  expect(screen.queryByText('No match')).toBeNull();
});
