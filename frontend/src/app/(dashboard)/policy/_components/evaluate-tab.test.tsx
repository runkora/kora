import { expect, it, vi } from 'vitest';
import { fireEvent, screen } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { EvaluateTab } from './evaluate-tab';
import { EXPLAIN, EXPLAIN_NO_SCOPES } from './policy-mock-data';
import { fetchPolicyScopesExplain } from '../_services/policy-client';

vi.mock('../_services/policy-client', () => ({ fetchPolicyScopesExplain: vi.fn() }));

it('distinguishes a person with no direct grants from an empty session', async () => {
  vi.mocked(fetchPolicyScopesExplain).mockResolvedValueOnce({
    data: { ...EXPLAIN_NO_SCOPES, principal_type: 'HUMAN', principal_id: 'other' },
    error: null,
  });
  renderWithProviders(
    <EvaluateTab
      initialExplain={EXPLAIN}
      availableScopes={[]}
      availableRoles={[]}
      initialError={null}
    />,
  );
  expect(screen.getByText(/Your effective scopes/)).toBeVisible();
  fireEvent.change(screen.getByDisplayValue(EXPLAIN.principal_id), { target: { value: 'other' } });
  expect(screen.queryByText(/Your effective scopes/)).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Look up' }));
  expect(await screen.findByText(/Role access is unknown/)).toBeVisible();
  expect(screen.queryByText(/has no permissions/)).toBeNull();
});
