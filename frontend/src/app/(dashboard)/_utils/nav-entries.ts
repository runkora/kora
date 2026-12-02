import type { IconName } from '@runkora/hades';

import { APP_ROUTES, AppRoute } from '@runkora/lib/routing';

// ─── Types ────────────────────────────────────────────────────────────────────

export type NavEntry = {
  label: string;
  href: AppRoute;
  icon: IconName;
  badge?: number;
  wip?: boolean;
  requiredScope?: string;
  /** Show the entry when the user holds a scope below `requiredScope`, as the page lists per resource. */
  allowNarrowerScope?: boolean;
};

export type NavGroup = { label: string; items: NavEntry[] };

// ─── Nav arrays ───────────────────────────────────────────────────────────────

const MAIN_NAV: NavEntry[] = [
  { label: 'Runs', href: APP_ROUTES.runs, icon: 'play-circle' },
  {
    label: 'Agents',
    href: APP_ROUTES.agents.list,
    icon: 'bot',
    requiredScope: 'agents:types:read',
    allowNarrowerScope: true,
  },
  {
    label: 'Connections',
    href: APP_ROUTES.connections,
    icon: 'network',
    requiredScope: 'platform:connections:read',
  },
  {
    label: 'Integrations',
    href: APP_ROUTES.integrations.list,
    icon: 'webhook',
    requiredScope: 'platform:integrations:read',
  },
  { label: 'MCP Servers', href: APP_ROUTES.mcpGateway.servers, icon: 'server' },
  {
    label: 'Environments',
    href: APP_ROUTES.environments,
    icon: 'layers',
    requiredScope: 'agents:environments:read',
  },
  { label: 'Skills', href: APP_ROUTES.skills.root, icon: 'box', requiredScope: 'skills:read' },
  {
    label: 'Triggers',
    href: APP_ROUTES.triggers,
    icon: 'zap',
    requiredScope: 'triggers:read',
  },
  { label: 'Events', href: APP_ROUTES.events, icon: 'activity', requiredScope: 'events:read' },
];

const POLICY_NAV: NavEntry[] = [
  {
    label: 'Overview',
    href: APP_ROUTES.policy.overview,
    icon: 'bar-chart',
    requiredScope: 'platform:grants:read',
  },
  {
    label: 'Grants',
    href: APP_ROUTES.policy.grants,
    icon: 'shield-check',
    requiredScope: 'platform:grants:read',
  },
  {
    label: 'Roles',
    href: APP_ROUTES.policy.roles,
    icon: 'user-check',
    requiredScope: 'platform:roles:read',
  },
  {
    label: 'Vocabulary',
    href: APP_ROUTES.policy.vocabulary,
    icon: 'library',
    requiredScope: 'platform:grants:read',
  },
  {
    label: 'Routes',
    href: APP_ROUTES.policy.routes,
    icon: 'route',
    requiredScope: 'platform:grants:read',
  },
  {
    label: 'Evaluate',
    href: APP_ROUTES.policy.evaluate,
    icon: 'flask',
    requiredScope: 'platform:grants:read',
  },
];

export const MODEL_GATEWAY_NAV: NavEntry[] = [
  {
    label: 'Overview',
    href: APP_ROUTES.modelGateway.overview,
    icon: 'bar-chart',
    requiredScope: 'platform:analytics:read',
  },
  {
    label: 'Models',
    href: APP_ROUTES.modelGateway.models,
    icon: 'sparkles',
    requiredScope: 'inference:list',
  },
  {
    label: 'Catalog',
    href: APP_ROUTES.modelGateway.catalog,
    icon: 'layers',
    requiredScope: 'platform:catalog:read',
  },
  { label: 'My Usage', href: APP_ROUTES.modelGateway.myUsage, icon: 'line-chart' },
  {
    label: 'Analytics',
    href: APP_ROUTES.modelGateway.analytics,
    icon: 'bar-chart',
    requiredScope: 'platform:analytics:read',
  },
  {
    label: 'Budgets',
    href: APP_ROUTES.modelGateway.budgets,
    icon: 'dollar-sign',
    requiredScope: 'platform:budgets:read',
  },
  { label: 'Logs', href: APP_ROUTES.modelGateway.logs, icon: 'activity' },
  { label: 'API Keys', href: APP_ROUTES.modelGateway.keys, icon: 'key' },
  { label: 'Setup', href: APP_ROUTES.modelGateway.setup, icon: 'wrench' },
];

// ─── Groups ───────────────────────────────────────────────────────────────────

export const NAV_GROUPS: NavGroup[] = [
  { label: 'Control Plane', items: MAIN_NAV },
  { label: 'Policy', items: POLICY_NAV },
  { label: 'Model Gateway', items: MODEL_GATEWAY_NAV },
];
