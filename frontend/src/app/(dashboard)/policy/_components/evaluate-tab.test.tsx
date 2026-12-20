import { expect, it, vi } from 'vitest';
import { fireEvent, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { renderWithProviders } from '@runkora/test-utils';
import { EvaluateTab } from './evaluate-tab';
import { EXPLAIN, EXPLAIN_NO_SCOPES } from './policy-mock-data';
import { fetchPolicyScopesExplain, simulatePolicyCheck } from '../_services/policy-client';

vi.mock('../_services/policy-client', () => ({
  fetchPolicyScopesExplain: vi.fn(),
  simulatePolicyCheck: vi.fn(),
}));
vi.mock('../_actions/grants', () => ({ searchUsersAction: vi.fn() }));

const other = { type: 'HUMAN' as const, id: 'other', label: 'Maya Chen' };
const agent = { type: 'AGENT' as const, id: 'spiffe://test/agent/release', label: 'Release bot' };
const props = {
  initialExplain: EXPLAIN,
  initialError: null,
  target: { type: 'HUMAN' as const, id: EXPLAIN.principal_id },
  callerId: EXPLAIN.principal_id,
  availableScopes: [
    { scope: 'agents:read' },
    { scope: 'agents:runs:release:read' },
    { scope: 'platform:grants:write' },
  ],
  principals: [agent, other],
  availableRoles: ['ml-engineer'],
};

it('distinguishes someone with no direct match from an empty session and clears stale sources', async () => {
  vi.mocked(fetchPolicyScopesExplain).mockResolvedValueOnce({
    data: { ...EXPLAIN_NO_SCOPES, principal_type: 'HUMAN', principal_id: 'other' },
    error: null,
  });
  renderWithProviders(<EvaluateTab {...props} initialScope="agents:read" />);
  expect(screen.getByText(/Role · ml-engineer/)).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Enter ID' }));
  fireEvent.change(screen.getByLabelText('Principal ID'), { target: { value: ' other ' } });
  expect(screen.queryByText(/Role · ml-engineer/)).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Look up' }));
  expect(await screen.findByText(/Role access is unknown/)).toBeVisible();
  expect(screen.getByText('No direct match')).toBeVisible();
  expect(fetchPolicyScopesExplain).toHaveBeenCalledWith('HUMAN', 'other');
});

it('shows covering roles and grants with activity links when permitted', () => {
  renderWithProviders(<EvaluateTab {...props} initialScope="agents:runs:release:read" />, {
    scopes: ['events:read'],
  });
  expect(screen.getByText('Permission found')).toBeVisible();
  expect(screen.getByText(/Role · ml-engineer/)).toBeVisible();
  expect(screen.getByText(/Direct grant · grt/)).toBeVisible();
  expect(screen.getByRole('link', { name: 'View activity' })).toHaveAttribute(
    'href',
    expect.stringContaining('principal=dev%40kora.example'),
  );
});

it('does not treat a narrower permission as broad access', () => {
  const scopes = ['agents:runs:release:read'];
  const data = {
    ...EXPLAIN,
    from_roles: [],
    from_grants: [{ grant_id: 'specific', scopes }],
    effective_scopes: scopes,
  };
  renderWithProviders(<EvaluateTab {...props} initialExplain={data} initialScope="agents:read" />);
  expect(screen.getByText('Limited access')).toBeVisible();
  expect(screen.getByText(/Direct grant · specific/)).toBeVisible();
  expect(screen.queryByRole('link', { name: 'View activity' })).toBeNull();
});

it('finds named principals and uses the selected resource path for simulation', async () => {
  const user = userEvent.setup();
  vi.mocked(simulatePolicyCheck).mockResolvedValueOnce({
    data: { allow: true, reason: 'permission granted' },
    error: null,
  });
  renderWithProviders(<EvaluateTab {...props} />);
  await user.click(screen.getByRole('tab', { name: 'Simulation' }));
  await user.click(screen.getByLabelText('Who'));
  await user.type(await screen.findByRole('combobox'), 'maya');
  await user.click(screen.getByRole('option', { name: /Maya Chen/ }));
  await user.click(screen.getByLabelText('Permission'));
  await user.click(await screen.findByRole('option', { name: /Read runs · Release/ }));
  await user.click(screen.getByLabelText('Assumed role'));
  await user.click(await screen.findByRole('option', { name: 'ml-engineer' }));
  expect(screen.getByText(/cannot confirm membership/)).toBeVisible();
  await user.click(screen.getByRole('button', { name: 'Run simulation' }));
  expect(await screen.findByText('Allowed in simulation')).toBeVisible();
  expect(simulatePolicyCheck).toHaveBeenCalledWith({
    principal_type: 'HUMAN',
    principal_id: 'other',
    action: 'read',
    resource: { type: 'agents', path: ['runs', 'release'] },
    roles: ['ml-engineer'],
  });
  await user.click(screen.getByLabelText('Who'));
  await user.click(await screen.findByRole('option', { name: /Release bot/ }));
  expect(screen.queryByText('Allowed in simulation')).toBeNull();
  expect(screen.queryByLabelText('Assumed role')).toBeNull();
  expect(screen.getByText(/Delegated runs/)).toBeVisible();
});

it('can still check a permission when roles fail to load', async () => {
  renderWithProviders(
    <EvaluateTab {...props} rolesError="Cannot load roles." initialScope="agents:read" />,
  );
  await userEvent.click(screen.getByRole('tab', { name: 'Simulation' }));
  expect(screen.getByText(/Cannot load roles.*without assuming a role/)).toBeVisible();
  expect(screen.getByLabelText('Assumed role')).toBeDisabled();
  expect(screen.getByRole('button', { name: 'Run simulation' })).toBeEnabled();
});

it('keeps a grant link readable when vocabulary is missing and disables simulation', async () => {
  renderWithProviders(
    <EvaluateTab
      {...props}
      availableScopes={[]}
      initialScope="agents:read"
      scopesError="Cannot load scopes."
    />,
  );
  expect(screen.getByText('Permission found')).toBeVisible();
  expect(screen.getByText('Cannot load scopes.')).toBeVisible();
  expect(screen.getByLabelText('Permission')).toBeDisabled();
  await userEvent.click(screen.getByRole('tab', { name: 'Simulation' }));
  expect(screen.getByRole('button', { name: 'Run simulation' })).toBeDisabled();
});

it('keeps long MCP descriptions searchable without filling the field and carries the selection into lookup', async () => {
  const user = userEvent.setup();
  const scope = 'mcp:kora:identity:users:list:use';
  const description =
    'List people in the tenant, including their display names and email addresses. Search by name or ID.';
  vi.mocked(simulatePolicyCheck).mockResolvedValueOnce({
    data: { allow: false, reason: 'deny:no_matching_grant' },
    error: null,
  });
  renderWithProviders(<EvaluateTab {...props} availableScopes={[{ scope, description }]} />);
  await user.click(screen.getByRole('tab', { name: 'Simulation' }));
  await user.click(screen.getByLabelText('Permission'));
  await user.type(await screen.findByRole('combobox'), 'display names');
  await user.click(screen.getByRole('option', { name: /Identity \/ users \/ list/ }));
  const field = screen.getByLabelText('Permission');
  expect(field).toHaveTextContent('Use · kora · Identity / users / list');
  expect(field).not.toHaveTextContent(description);
  await user.click(screen.getByRole('button', { name: 'Run simulation' }));
  expect(await screen.findByText('Denied in simulation')).toBeVisible();
  vi.mocked(fetchPolicyScopesExplain).mockResolvedValueOnce({ data: EXPLAIN, error: null });
  await user.click(screen.getByRole('button', { name: 'View sources' }));
  expect(screen.getByRole('tab', { name: 'Permission lookup' })).toHaveAttribute(
    'aria-selected',
    'true',
  );
  expect(screen.getByLabelText('Permission')).toHaveTextContent('Identity / users / list');
  expect(await screen.findByText('No match')).toBeVisible();
});
