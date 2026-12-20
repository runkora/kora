/**
 * routes.ts
 *
 * Single source of truth for every internal page route in the kora app.
 *
 * Add a new entry here when adding a new page. Removing an entry here
 * will produce a compile error at every `AppLink` call site that
 * references the deleted route — dead links cannot be silently introduced.
 *
 * Import the `AppRoute` type when you need to accept or store a route
 * value outside of an `AppLink` (e.g. in a `redirect()` call or a
 * nav config array).
 *
 * @example
 *   import { APP_ROUTES, type AppRoute } from '@runkora/lib/routing';
 */

import { ApiRoute } from './api-routes';

// ── Page routes ───────────────────────────────────────────────────────────────

/** The Triggers page query keys that open one trigger's or one delivery's modal. */
export const TRIGGER_LINK = {
  trigger: 'trigger',
  /** Lists only the triggers on the source of this name. */
  source: 'source',
  tab: 'tab',
  deliveriesTab: 'deliveries',
  delivery: 'delivery',
} as const;

/** The profile page query keys that carry the result of an account link sign-in. */
export const PROFILE_LINK = {
  linked: 'linked',
  error: 'link_error',
} as const;

/** The Integrations page's tabs. The selected tab is in the `tab` query; none is Integrations. */
export const INTEGRATIONS_TABS = ['integrations', 'connections', 'mcp-servers'] as const;
export type IntegrationsTab = (typeof INTEGRATIONS_TABS)[number];
export const INTEGRATIONS_TAB_PARAM = 'tab';
/** The Connections tab query key that opens one connection's detail. */
export const CONNECTION_PARAM = 'connection';

/** A query as a page reads it, or as the browser holds it. */
type Query = URLSearchParams | Record<string, string | string[] | undefined>;

/** The Integrations page on one tab. Other params in `query` are kept. */
function integrationsTab(tab: IntegrationsTab, query: Query = {}): string {
  const params = new URLSearchParams();
  const entries = query instanceof URLSearchParams ? query.entries() : Object.entries(query);
  for (const [key, value] of entries) {
    for (const v of [value ?? []].flat()) params.append(key, v);
  }
  if (tab === 'integrations') params.delete(INTEGRATIONS_TAB_PARAM);
  else params.set(INTEGRATIONS_TAB_PARAM, tab);
  const search = params.toString();
  return search ? `/integrations?${search}` : '/integrations';
}

/** A run's own page. */
const runPath = (slug: string, runId: string) => `/agents/${slug}/runs/${runId}` as const;

export const APP_ROUTES = {
  home: '/',
  login: '/login',
  chat: '/chat',
  /** The chat page with one agent selected. */
  chatWith: (slug: string) => `/chat?agent=${encodeURIComponent(slug)}` as const,
  /**
   * OIDC authorization code callback — registered as the `redirect_uri` for
   * the browser-side OIDC client. Not navigated to directly; listed here so
   * it can be referenced in `PUBLIC_PATHS` without a bare string literal.
   */
  authCallback: '/auth/callback',

  // ── Control Plane ────────────────────────────────────────────────────────
  /** Every run the viewer can read; `home` redirects here. */
  runs: '/runs',
  agents: {
    list: '/agents' as const,
    /** Opens the agent builder modal over the agents list (?agent=new). */
    new: '/agents?agent=new' as const,
    detail: (slug: string) => `/agents/${slug}` as const,
    /**
     * `runsQuery` marks a run opened from the Runs page: its back link returns there with that
     * query, so the filters come back.
     */
    run: (slug: string, runId: string, runsQuery?: string) => {
      const path = runPath(slug, runId);
      if (runsQuery === undefined) return path;
      const query = new URLSearchParams({ from: 'runs' });
      if (runsQuery) query.set('runs', runsQuery);
      return `${path}?${query.toString()}` as const;
    },
    /** A run opened from the chat page: its left pane lists the viewer's own runs. */
    chatRun: (slug: string, runId: string) => `${runPath(slug, runId)}?from=chat` as const,
  },
  integrations: {
    list: '/integrations',
    tab: integrationsTab,
    detail: (name: string) => `/integrations/${encodeURIComponent(name)}` as const,
  },
  environments: '/environments',
  triggers: '/triggers',
  /** The Triggers page listing only the triggers on one source, by its name. */
  triggersOnSource: (name: string) =>
    `/triggers?${TRIGGER_LINK.source}=${encodeURIComponent(name)}` as const,
  /** Opens the Triggers page on one trigger's modal. */
  trigger: (id: string) => `/triggers?${TRIGGER_LINK.trigger}=${encodeURIComponent(id)}` as const,
  /** Opens the Triggers page's Deliveries tab on one delivery's modal. */
  triggerDelivery: (id: string) =>
    `/triggers?${TRIGGER_LINK.tab}=${TRIGGER_LINK.deliveriesTab}&${TRIGGER_LINK.delivery}=${encodeURIComponent(id)}` as const,
  events: '/events',
  mcpGateway: {
    server: (slug: string) => `/mcp-gateway/${slug}` as const,
  },
  skills: {
    root: '/skills',
    /** A skill is addressed by its folder path; each segment is encoded on its own. */
    skill: (slug: string, path: string) =>
      `/skills/${encodeURIComponent(slug)}/${path.split('/').map(encodeURIComponent).join('/')}` as const,
    /** The Skills page open on its Bundles tab. */
    bundles: '/skills?tab=bundles',
    bundle: (slug: string) => `/skills/bundles/${encodeURIComponent(slug)}` as const,
  },

  // ── Policy ───────────────────────────────────────────────────────────────
  policy: {
    root: '/policy',
    overview: '/policy/overview',
    grants: '/policy/grants',
    roles: '/policy/roles',
    vocabulary: '/policy/vocabulary',
    routes: '/policy/routes',
    evaluate: '/policy/evaluate',
  },
  identity: '/identity',

  // ── Account ─────────────────────────────────────────────────────────────
  profile: '/profile',
  preferences: '/settings/preferences',
  connectedAccounts: '/settings/connected-accounts',
  myAccess: '/settings/my-access',
  accessForScope: (scope: string) =>
    `/settings/my-access?scope=${encodeURIComponent(scope)}` as const,
  apiKeys: '/settings/api-keys',

  // ── System ───────────────────────────────────────────────────────────────
  storage: '/storage',
  settings: '/settings',

  // ── Model Gateway ─────────────────────────────────────────────────────────
  modelGateway: {
    overview: '/model-gateway/overview',
    models: '/model-gateway/models',
    catalog: '/model-gateway/catalog',
    myUsage: '/model-gateway/my-usage',
    analytics: '/model-gateway/analytics',
    analyticsPrincipal: (id: string) =>
      `/model-gateway/analytics/principals/${encodeURIComponent(id)}` as const,
    budgets: '/model-gateway/budgets',
    logs: '/model-gateway/logs',
    setup: '/model-gateway/setup',
  },
} as const;

/**
 * Recursively extracts every leaf string value from a nested const object.
 * Used so that `AppRoute` covers both flat and grouped route entries.
 */
type LeafRoutes<T> = T extends string
  ? T
  : T extends Record<string, unknown>
    ? { [K in keyof T]: LeafRoutes<T[K]> }[keyof T]
    : never;

/**
 * Every valid internal page route in the kora app.
 *
 * This is a compile-time exhaustive union — passing a string that is not
 * in `APP_ROUTES` to an `AppLink` is a TypeScript error.
 */
export type AppRoute = LeafRoutes<typeof APP_ROUTES>;

// ── Public paths ──────────────────────────────────────────────────────────────

/**
 * Paths that do not require an authenticated session.
 *
 * Consumed by the Edge middleware (`proxy.ts`) to skip the session check.
 * Both page routes and BFF API routes are included so the middleware lets
 * the auth flow through end-to-end without interruption.
 */
export const PUBLIC_PATHS: ReadonlySet<string> = new Set([
  APP_ROUTES.login,
  // OIDC callback page — receives the code/state from the provider and
  // completes the browser-side token exchange before posting to the BFF.
  APP_ROUTES.authCallback,
  // BFF session endpoint — POST (seal session) and GET (read session) are
  // both public because they are called during and after the auth flow.
  ApiRoute.session.POST(),
  // Logout is always reachable so an expired session can still be cleared.
  ApiRoute.logout.POST(),
  // Health endpoint — must be reachable without a session for monitoring and
  // external load balancer health checks that come through the Istio gateway.
  ApiRoute.health.GET(),
  // Home Realm Discovery — resolves OIDC tenant config from an email address.
  // Must be public because it is called before any session exists (pre-auth).
  // The middleware matches pathname only (no query string), so we register the
  // bare path here rather than a URL with ?email= baked in.
  ApiRoute.discover.PATH(),
  // MCP OAuth consent page + its decision endpoint — both do their own session
  // check (SSO reuse) and cold-start login redirect, preserving the FULL authorize
  // URL (including the OAuth query) in `next`. The middleware must not intercept
  // them, or it would redirect with pathname-only `next` and drop the OAuth params
  // through login.
  '/mcp/authorize',
  '/api/mcp/authorize',
  // Account link callback: it checks the session itself, and keeps the sign-in's
  // result out of a login redirect that would drop the query.
  ApiRoute.integrationLinks.callback(),
]);

// ── Redirect safety ───────────────────────────────────────────────────────────

/**
 * Returns `true` when `path` is a safe relative redirect destination.
 * Rejects absolute URLs, protocol-relative URLs, and paths that start with
 * `//` to prevent open-redirect attacks.
 */
export function isSafeRedirectPath(path: string): boolean {
  if (!path || !path.startsWith('/')) return false;
  if (path.startsWith('//')) return false;
  try {
    // Reject anything that resolves to a different origin.
    const url = new URL(path, 'http://localhost');
    return url.origin === 'http://localhost';
  } catch {
    return false;
  }
}
