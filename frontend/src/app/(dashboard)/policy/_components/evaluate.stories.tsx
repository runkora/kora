import type { Meta, StoryObj } from '@storybook/react';
import { userEvent, within } from 'storybook/test';
import { sessionRoutes } from '@runkora/storybook/dashboard-frame';
import { toScopeOption } from '@runkora/components/scope-option';
import type { CheckSimulateRequest } from '../_types';
import { EvaluateTab } from './evaluate-tab';
import {
  POLICY_WRITE_SCOPES,
  AVAILABLE_ROLES,
  VOCABULARY,
  EXPLAIN,
  EXPLAIN_NO_SCOPES,
  ROLES,
} from './policy-mock-data';
import { policyParameters, withPolicy } from './policy-story-setup';

const maya = { type: 'HUMAN' as const, id: 'usr_9d51a3', label: 'Maya Chen' };
const agent = {
  type: 'AGENT' as const,
  id: 'spiffe://runkora.test/tenant/ten_8f3a21c0/agent/release-notes-writer',
  label: 'release-notes-writer',
};
const scopes = ['agents:read', 'inference:models:read'];
const mayaAccess = {
  ...EXPLAIN,
  principal_id: maya.id,
  from_roles: [],
  from_grants: [{ grant_id: 'grt_01j8w4n8c1', scopes }],
  effective_scopes: scopes,
};
function explanation(id: string | null) {
  if (id === EXPLAIN.principal_id) return EXPLAIN;
  if (id === maya.id) return mayaAccess;
  return { ...EXPLAIN_NO_SCOPES, principal_id: id ?? agent.id };
}

const simulate = ({ body }: { body: unknown }) => {
  const req = body as CheckSimulateRequest;
  const scope = [req.resource.type, ...(req.resource.path ?? []), req.action].join(':');
  const data = explanation(req.principal_id);
  const direct = data.from_grants.some((grant) => grant.scopes.includes(scope));
  const roles = req.roles
    ? ROLES.filter((role) => req.roles?.includes(role.role))
    : data.from_roles;
  const matched = roles.find((role) => role.scopes.includes(scope));
  return {
    data: {
      allow: direct || !!matched,
      reason: direct
        ? 'grant:' + scope
        : matched
          ? 'role:' + matched.role
          : 'deny:no_matching_grant',
    },
  };
};

const routes = {
  ...sessionRoutes([...POLICY_WRITE_SCOPES, 'events:read']),
  'POST /api/policy/evaluate/simulate': simulate,
  'GET /api/policy/evaluate/explain': ({ url }: { url: URL }) => ({
    data: explanation(url.searchParams.get('principal_id')),
  }),
};

const meta: Meta<typeof EvaluateTab> = {
  title: 'Pages/Policy/Evaluate',
  component: EvaluateTab,
  parameters: { ...policyParameters('/policy/evaluate') },
  decorators: withPolicy(routes),
  args: {
    initialExplain: EXPLAIN,
    availableScopes: VOCABULARY.map(toScopeOption),
    availableRoles: AVAILABLE_ROLES,
    callerId: EXPLAIN.principal_id,
    target: { type: 'HUMAN', id: EXPLAIN.principal_id },
    principals: [maya, agent],
    initialError: null,
  },
};

export default meta;
type Story = StoryObj<typeof EvaluateTab>;

export const Default: Story = {};
export const GrantLookup: Story = {
  args: { target: maya, initialExplain: mayaAccess, initialScope: 'agents:read' },
};
export const PartialLookup: Story = {
  args: { target: maya, initialExplain: mayaAccess, initialScope: 'agents:run:start' },
};
export const NoEffectiveScopes: Story = {
  args: { target: agent, initialExplain: { ...EXPLAIN_NO_SCOPES, principal_id: agent.id } },
};
export const LoadError: Story = {
  args: { initialExplain: null, initialError: 'Could not load permissions. Try again.' },
};

const runCheck = (scope: string, outcome: string): Story => ({
  args: { target: maya, initialExplain: mayaAccess, initialScope: scope },
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement);
    const body = within(canvasElement.ownerDocument.body);
    await userEvent.click(await canvas.findByRole('tab', { name: 'Simulation' }));
    await userEvent.click(await canvas.findByLabelText('Assumed role'));
    await userEvent.click(await body.findByRole('option', { name: 'ml-engineer' }));
    await userEvent.click(await canvas.findByRole('button', { name: 'Run simulation' }));
    await canvas.findByText(outcome);
  },
});

export const CheckAllowed: Story = runCheck('agents:run:start', 'Allowed in simulation');
export const CheckDenied: Story = runCheck('platform:grants:write', 'Denied in simulation');
