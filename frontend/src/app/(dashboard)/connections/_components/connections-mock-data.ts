import type { ConnectionRow } from '../_types';

const GITHUB_ACTIONS = [
  'metadata:read',
  'contents:read',
  'contents:write',
  'workflows:write',
  'issues:read',
  'issues:write',
  'pulls:read',
  'pulls:write',
  'ci:read',
  'ci:write',
  'deployments:read',
  'deployments:write',
  'security:read',
  'security:write',
  'secrets:read',
  'secrets:write',
  'admin:read',
  'admin:write',
  'members:read',
  'members:write',
  'org_projects:read',
  'org_projects:write',
];

/** A realistic catalog: a few adapters, one connection with no actions and one nobody attaches. */
export const MOCK_CONNECTIONS: ConnectionRow[] = [
  {
    // The connection the GitHub Integration github-example-org projects.
    name: 'github-example-org',
    adapter: 'github_app',
    integration: 'github-example-org',
    actions: GITHUB_ACTIONS,
    usedBy: [
      { slug: 'code-reviewer', name: 'Code Reviewer' },
      { slug: 'coder', name: 'Coder' },
      { slug: 'security-reviewer', name: 'Security Reviewer' },
    ],
  },
  {
    name: 'github-oss',
    adapter: 'github_app',
    actions: ['metadata:read', 'contents:read', 'pulls:read', 'issues:read', 'issues:write'],
    usedBy: [{ slug: 'issue-triager', name: 'Issue Triager' }],
  },
  {
    name: 'linear-product',
    adapter: 'linear',
    actions: ['issue:read', 'issue:write', 'project:read', 'comment:write'],
    usedBy: [{ slug: 'issue-triager', name: 'Issue Triager' }],
  },
  {
    name: 'google-workspace',
    adapter: 'google',
    actions: ['drive:read', 'docs:read', 'docs:write', 'calendar:read', 'gmail:read'],
    usedBy: [{ slug: 'research-assistant', name: 'Research Assistant' }],
  },
  {
    name: 'pagerduty-oncall',
    adapter: 'oauth2_generic',
    actions: ['incident:read', 'incident:write', 'oncall:read'],
    usedBy: [],
  },
  {
    name: 'prod-cluster',
    adapter: 'kubernetes',
    actions: ['pods:read', 'logs:read', 'deployments:read', 'deployments:write'],
    usedBy: [{ slug: 'incident-responder', name: 'Incident Responder' }],
  },
  {
    name: 'legacy-webhook',
    adapter: 'oauth2_generic',
    actions: [],
    usedBy: [],
  },
];

/** Enough rows to exercise scrolling, search and sorting. */
export const MANY_CONNECTIONS: ConnectionRow[] = [
  ...MOCK_CONNECTIONS,
  ...Array.from({ length: 22 }, (_, i): ConnectionRow => {
    const n = String(i + 1).padStart(2, '0');
    return {
      name: `github-team-${n}`,
      adapter: 'github_app',
      actions: GITHUB_ACTIONS.slice(0, 2 + (i % 8)),
      usedBy: i % 3 === 0 ? [{ slug: 'coder', name: 'Coder' }] : [],
    };
  }),
];
