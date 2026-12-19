import type { IconName } from '@runkora/hades';

import { hasScopeCovering, hasScopeWithin } from '@runkora/lib/permissions';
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
  // Every reader sees the page's MCP servers tab, so the entry needs no scope.
  { label: 'Integrations', href: APP_ROUTES.integrations.list, icon: 'webhook' },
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

const ACCESS_NAV: NavEntry[] = [
  {
    label: 'Direct grants',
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
    label: 'Check access',
    href: APP_ROUTES.policy.evaluate,
    icon: 'flask',
    requiredScope: 'platform:grants:read',
  },
];

export function accessLanding(scopes: string[]) {
  return ACCESS_NAV.find(
    (entry) => !entry.requiredScope || hasScopeCovering(scopes, entry.requiredScope),
  )?.href;
}

export const SETTINGS_GROUPS: NavGroup[] = [
  {
    label: 'Personal',
    items: [
      { label: 'Profile', href: APP_ROUTES.profile, icon: 'user' },
      { label: 'Preferences', href: APP_ROUTES.preferences, icon: 'settings-2' },
      { label: 'Connected accounts', href: APP_ROUTES.connectedAccounts, icon: 'webhook' },
      { label: 'My access', href: APP_ROUTES.myAccess, icon: 'shield-check' },
      { label: 'API keys', href: APP_ROUTES.apiKeys, icon: 'key' },
    ],
  },
  { label: 'Access control', items: ACCESS_NAV },
  {
    label: 'Diagnostics',
    items: [
      {
        label: 'Bundle status',
        href: APP_ROUTES.policy.overview,
        icon: 'file-check',
        requiredScope: 'platform:grants:read',
      },
      {
        label: 'Scope reference',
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
    ],
  },
];

export function inSettings(pathname: string) {
  return (
    pathname === APP_ROUTES.settings ||
    pathname.startsWith(`${APP_ROUTES.settings}/`) ||
    pathname === APP_ROUTES.profile ||
    pathname === APP_ROUTES.policy.root ||
    pathname.startsWith(`${APP_ROUTES.policy.root}/`)
  );
}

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
  { label: 'Setup', href: APP_ROUTES.modelGateway.setup, icon: 'wrench' },
];

// ─── Groups ───────────────────────────────────────────────────────────────────

export const NAV_GROUPS: NavGroup[] = [
  { label: 'Control Plane', items: MAIN_NAV },
  { label: 'Model Gateway', items: MODEL_GATEWAY_NAV },
];

export function visibleEntry(entry: NavEntry, scopes: string[]) {
  return (
    !entry.requiredScope ||
    (entry.allowNarrowerScope ? hasScopeWithin : hasScopeCovering)(scopes, entry.requiredScope)
  );
}

export const consolePages = NAV_GROUPS.flatMap((group) => group.items).filter(
  (entry) => !entry.wip,
);

export function homePage(href: string, scopes: string[]) {
  return (
    consolePages.find((entry) => entry.href === href && visibleEntry(entry, scopes))?.href ??
    APP_ROUTES.runs
  );
}
