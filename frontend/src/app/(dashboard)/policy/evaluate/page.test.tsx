import { expect, it, vi } from 'vitest';
import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { renderWithProviders } from '@runkora/test-utils';
import { fetchGrants, fetchScopesExplain } from '../_services/policy-server';
import { EXPLAIN, GRANTS, VOCABULARY } from '../_components/policy-mock-data';
import EvaluatePage from './page';

vi.mock('@runkora/server/session', () => ({
  getSession: async () => ({
    user: { sub: EXPLAIN.principal_id },
    accessToken: 'session',
    tenantId: 'tenant',
  }),
  isSessionValid: () => true,
}));
vi.mock('../_services/policy-server', () => ({
  fetchScopesExplain: vi.fn(),
  fetchRoles: async () => ({ ok: false, status: 403 }),
  fetchVocabulary: async () => ({ ok: true, data: { scopes: VOCABULARY } }),
  fetchGrants: vi.fn(async () => ({ ok: true, data: { grants: GRANTS, total: 112 } })),
}));
vi.mock('../_actions/grants', () => ({ searchUsersAction: vi.fn() }));
vi.mock('@runkora/server/services/identity-server', () => ({
  resolveUserDisplayNames: async () => new Map([['usr_9d51a3', 'Maya Chen']]),
}));
vi.mock('@runkora/server/triggers-client', () => ({
  listSources: async () => {
    throw new Error('forbidden');
  },
  listTriggers: async () => {
    throw new Error('forbidden');
  },
}));

it('opens the linked grant with a named principal, exact permission and limited role evidence', async () => {
  const target = { principal_type: 'HUMAN', principal_id: 'usr_9d51a3' };
  vi.mocked(fetchScopesExplain).mockResolvedValueOnce({
    ok: true,
    data: {
      ...EXPLAIN,
      ...target,
      from_roles: [],
      effective_scopes: ['agents:read'],
    },
  });
  renderWithProviders(
    await EvaluatePage({ searchParams: Promise.resolve({ ...target, scope: 'agents:read' }) }),
  );
  expect(fetchScopesExplain).toHaveBeenCalledWith('session', 'HUMAN', target.principal_id);
  expect(screen.getByLabelText('Who')).toHaveTextContent('Maya Chen');
  expect(screen.getByLabelText('Action and resource')).toHaveTextContent('List and inspect agents');
  expect(screen.getByText('Permission found')).toBeVisible();
  expect(screen.getByText(/Role access is unknown/)).toBeVisible();
  expect(screen.getByText(/Showing the first/)).toBeVisible();
  await userEvent.click(screen.getByLabelText('Who'));
  expect(await screen.findByRole('option', { name: /ci-failure-investigator/ })).toBeVisible();
  expect(screen.queryByRole('option', { name: /pat_5e0b72c4/ })).toBeNull();
});

it('keeps Check access available without a loading warning for viewers who cannot list grants', async () => {
  vi.mocked(fetchGrants).mockResolvedValueOnce({ ok: false, status: 403, message: 'Forbidden' });
  vi.mocked(fetchScopesExplain).mockResolvedValueOnce({ ok: true, data: EXPLAIN });
  renderWithProviders(await EvaluatePage({ searchParams: Promise.resolve({}) }));
  expect(screen.getByLabelText('Who')).toBeVisible();
  expect(screen.queryByText(/Could not load direct grants/)).toBeNull();
});

it('never substitutes the current caller for an unsupported PAT link', async () => {
  renderWithProviders(
    await EvaluatePage({
      searchParams: Promise.resolve({ principal_type: 'PAT', principal_id: 'key' }),
    }),
  );
  expect(screen.getByText(/Invalid principal/)).toBeVisible();
  expect(screen.queryByText('Session permissions')).toBeNull();
});
