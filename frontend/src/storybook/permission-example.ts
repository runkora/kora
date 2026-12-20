const teams = ['release', 'billing', 'security', 'platform', 'support', 'data'];
const jobs = [
  'auditor',
  'build-monitor',
  'change-reviewer',
  'coordinator',
  'dependency-check',
  'incident-triage',
  'notes-writer',
  'pipeline-watch',
  'qa-assistant',
  'risk-analyst',
  'rollout-monitor',
  'test-runner',
];
const agentPermissions = teams.flatMap((team) =>
  jobs.flatMap((job) => {
    const slug = team + '-' + job;
    const view = 'agents:types:' + slug + ':read';
    const read = 'agents:runs:' + slug + ':read';
    return [
      { scope: view },
      { scope: read, requires: [view] },
      { scope: 'agents:runs:' + slug + ':write', requires: [read] },
    ];
  }),
);
export const agentScopes = agentPermissions.map(({ scope }) => scope);
const metadata = 'connection:github:metadata:read';
const github = ['issues:read', 'pulls:read', 'pulls:write', 'ci:read'].map(
  (s) => 'connection:github:' + s,
);
const tool = 'mcp:github:review_pull_request:use';
const scopes = [
  metadata,
  ...github,
  tool,
  'mcp:invoke',
  'mcp:github:use',
  'skills:bundle:use',
  'skills:bundles:write',
  'skills:read',
  'triggers:write',
  'inference:use',
  'inference:anthropic:use',
  'inference:anthropic:haiku:use',
  'mcp:github:list_issues:use',
  'connection:github:read',
  'connection:slack:channels:read',
  'connection:slack:messages:write',
  'mcp:slack:send_message:use',
  'connection:billing:invoices:read',
  'mcp:search:find_documents:use',
  'egress:internal:connect',
  'trigger:fire',
  'triggers:read',
  'platform:integrations:read',
  'inference:invoke',
  'inference:list',
  'platform:grants:read',
  'platform:roles:read',
];

export const permissionExample = {
  availableScopes: [...agentScopes, ...scopes],
  integrations: [
    {
      name: 'github',
      provider: 'github' as const,
      display_name: 'runkora',
      connection: 'github',
      mcp_server: 'github',
    },
    {
      name: 'slack',
      provider: 'slack' as const,
      display_name: 'Engineering',
      connection: 'slack',
      mcp_server: 'slack',
    },
  ],

  scopeOptions: [
    ...agentPermissions,
    ...scopes.map((scope) => ({
      scope,
      requires:
        scope === tool
          ? ['connection:github:pulls:write', 'mcp:invoke']
          : scope === 'mcp:github:list_issues:use'
            ? ['connection:github:issues:read', 'mcp:invoke']
            : scope.startsWith('mcp:') && scope.endsWith(':use')
              ? ['mcp:invoke']
              : github.includes(scope)
                ? [metadata]
                : undefined,
    })),
  ],
};
