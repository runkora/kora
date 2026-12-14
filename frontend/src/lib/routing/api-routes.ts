/**
 * api-routes.ts
 *
 * Single source of truth for every BFF (Backend-for-Frontend) API route in
 * the kora app.
 *
 * Each entry is keyed by route name, then by HTTP method. Methods are
 * functions so that routes with optional query parameters can be built
 * type-safely at the call site rather than via string concatenation.
 *
 * Add a new entry here when adding a new BFF route handler under
 * `src/app/api/`. Removing an entry will produce a compile error at every
 * call site that references the deleted route.
 *
 * @example
 *   import { ApiRoute } from '@runkora/lib/routing';
 *
 *   // Without parameter
 *   fetch(ApiRoute.logout.POST(), { method: 'POST' });
 *
 *   // With body
 *   fetch(ApiRoute.session.POST(), { method: 'POST', body: JSON.stringify({ id_token }) });
 */

import type { AgentInsightsPeriod } from '@runkora/shared/api';

// ── Base segments ─────────────────────────────────────────────────────────────

const AUTH_BASE = '/api/auth' as const;
const API_BASE = '/api' as const;

// ── Route registry ────────────────────────────────────────────────────────────

export const ApiRoute = {
  /**
   * `/api/health`
   *
   * Reachable without a session — used by monitoring and load-balancer health
   * checks that arrive through the Istio gateway.
   */
  health: {
    GET: (): `${typeof API_BASE}/health` => `${API_BASE}/health`,
  },

  /**
   * `/api/identity/health`
   *
   * Proxies the identity service health check server-side so the browser never
   * communicates with the Go API directly. Displayed by the HealthStatus
   * component on the dashboard.
   */
  identityHealth: {
    GET: (): `${typeof API_BASE}/identity/health` => `${API_BASE}/identity/health`,
  },

  /**
   * `/api/identity/users`
   *
   * Returns all users in the caller's tenant. Does not require the
   * analytics scope — safe to call from admin pages.
   */
  identityUsers: {
    GET: (): `${typeof API_BASE}/identity/users` => `${API_BASE}/identity/users`,
  },

  /**
   * `/api/identity/user-names?ids=`
   *
   * The display names of people by id. Needs no directory scope.
   */
  identityUserNames: {
    GET: (ids: string[]): `${typeof API_BASE}/identity/user-names?${string}` =>
      `${API_BASE}/identity/user-names?${new URLSearchParams({ ids: ids.join(',') }).toString()}`,
  },

  /**
   * `/api/auth/logout`
   *
   * Revokes the kora tokens server-side (best-effort) and destroys the
   * iron-session cookie, then redirects to `/login`.
   */
  logout: {
    POST: (): `${typeof AUTH_BASE}/logout` => `${AUTH_BASE}/logout`,
  },

  /**
   * `/api/auth/session`
   *
   * POST — called by the OIDC callback page with `{ id_token }` to exchange
   *        the provider id_token for a kora session cookie.
   *
   * GET  — returns the public (non-sensitive) portion of the current session
   *        for client components that need to know who is logged in.
   */
  session: {
    POST: (): `${typeof AUTH_BASE}/session` => `${AUTH_BASE}/session`,
    GET: (): `${typeof AUTH_BASE}/session` => `${AUTH_BASE}/session`,
  },

  /**
   * `/api/auth/discover?email=user@example.com`
   *
   * GET — Home Realm Discovery (docs/adr/2026-04-01-home-realm-discovery-and-email-based-tenant-routing.md). Resolves the OIDC tenant config
   *       for a given email address by matching the email domain against
   *       registered tenant email domains.
   *
   * Returns `{ tenant_id, issuer_url, client_id, scopes }` — never the client secret.
   */
  discover: {
    /**
     * The bare path without query parameters — use this in `PUBLIC_PATHS`
     * because the middleware matches `pathname` (no query string) against the
     * set. `GET(email)` cannot be used there since it always includes `?email=`.
     */
    PATH: (): `${typeof AUTH_BASE}/discover` => `${AUTH_BASE}/discover`,
    GET: (email: string): `${typeof AUTH_BASE}/discover?email=${string}` =>
      `${AUTH_BASE}/discover?email=${encodeURIComponent(email)}`,
  },

  /**
   * `/api/models`
   *
   * GET — proxies to the Go inference gateway `GET /v1/models` and returns
   *       the models the caller can use. Requires an authenticated session.
   */
  models: {
    GET: (): `${typeof API_BASE}/models` => `${API_BASE}/models`,
  },

  /**
   * `/api/policy/stats`
   *
   * GET — proxies to the policy-service `GET /api/v1/policy/stats`.
   */
  policyStats: {
    GET: (): `${typeof API_BASE}/policy/stats` => `${API_BASE}/policy/stats`,
  },

  /**
   * `/api/policy/grants`
   *
   * GET  — list grants for the caller's tenant.
   * POST — create a new grant.
   */
  policyGrants: {
    GET: (): `${typeof API_BASE}/policy/grants` => `${API_BASE}/policy/grants`,
    POST: (): `${typeof API_BASE}/policy/grants` => `${API_BASE}/policy/grants`,
  },

  /**
   * `/api/policy/grants/[id]`
   *
   * DELETE — revoke a grant by ID.
   */
  policyGrant: {
    DELETE: (id: string): `${typeof API_BASE}/policy/grants/${string}` =>
      `${API_BASE}/policy/grants/${id}`,
  },

  /**
   * `/api/policy/roles`
   *
   * GET — list role→scope mappings for the caller's tenant.
   * PUT — create or replace a role→scope mapping.
   */
  policyRoles: {
    GET: (): `${typeof API_BASE}/policy/roles` => `${API_BASE}/policy/roles`,
    PUT: (): `${typeof API_BASE}/policy/roles` => `${API_BASE}/policy/roles`,
  },

  /**
   * `/api/policy/roles/[role]`
   *
   * DELETE — remove a role→scope mapping.
   */
  policyRole: {
    DELETE: (role: string): `${typeof API_BASE}/policy/roles/${string}` =>
      `${API_BASE}/policy/roles/${encodeURIComponent(role)}`,
  },

  /**
   * `/api/policy/vocabulary`
   *
   * GET — list scope vocabulary with optional usage counts.
   */
  policyVocabulary: {
    GET: (): `${typeof API_BASE}/policy/vocabulary` => `${API_BASE}/policy/vocabulary`,
  },

  /**
   * `/api/policy/routes`
   *
   * GET — list all registered route→scope mappings.
   */
  policyRoutes: {
    GET: (): `${typeof API_BASE}/policy/routes` => `${API_BASE}/policy/routes`,
  },

  /**
   * `/api/policy/evaluate/explain`
   *
   * GET — scope explain for a principal (proxies to policy-service).
   */
  policyExplain: {
    GET: (): `${typeof API_BASE}/policy/evaluate/explain` => `${API_BASE}/policy/evaluate/explain`,
  },

  /**
   * `/api/policy/evaluate/simulate`
   *
   * POST — simulate a policy check (proxies to policy-service).
   */
  policySimulate: {
    POST: (): `${typeof API_BASE}/policy/evaluate/simulate` =>
      `${API_BASE}/policy/evaluate/simulate`,
  },

  /**
   * `/api/usage`
   *
   * GET — proxies to the Go inference gateway `GET /v1/usage` and returns
   *       inference usage records for the authenticated user. Accepts an
   *       optional `key` query param to filter by a specific API key (PAT UUID)
   *       and an optional `cursor` for cursor-based pagination.
   */
  usage: {
    GET: (params?: { key?: string; cursor?: string }): string => {
      const qs = new URLSearchParams();
      if (params?.key) qs.set('key', params.key);
      if (params?.cursor) qs.set('cursor', params.cursor);
      const q = qs.toString();
      return q ? `${API_BASE}/usage?${q}` : `${API_BASE}/usage`;
    },
  },

  /**
   * `/api/analytics/me`
   *
   * GET — proxies to the Go inference gateway `GET /v1/analytics/me` and returns
   *       personal aggregated analytics for the authenticated principal.
   *       Accepts optional `days` (7 | 30 | 90), `granularity`, and `token_id` params.
   */
  analyticsMe: {
    GET: (params?: { days?: number; granularity?: string; tokenId?: string }): string => {
      const qs = new URLSearchParams();
      if (params?.days !== undefined) qs.set('days', String(params.days));
      if (params?.granularity) qs.set('granularity', params.granularity);
      if (params?.tokenId) qs.set('token_id', params.tokenId);
      const q = qs.toString();
      return q ? `${API_BASE}/analytics/me?${q}` : `${API_BASE}/analytics/me`;
    },
  },

  /**
   * `/api/analytics`
   *
   * GET — proxies to the Go inference gateway `GET /v1/analytics` and returns
   *       tenant-wide aggregated analytics. Requires `platform:analytics:read` scope.
   *       Accepts optional `days` (7 | 30 | 90), `granularity`, and `model_id` params.
   */
  analytics: {
    GET: (params?: { days?: number; granularity?: string; modelId?: string }): string => {
      const qs = new URLSearchParams();
      if (params?.days !== undefined) qs.set('days', String(params.days));
      if (params?.granularity) qs.set('granularity', params.granularity);
      if (params?.modelId) qs.set('model_id', params.modelId);
      const q = qs.toString();
      return q ? `${API_BASE}/analytics?${q}` : `${API_BASE}/analytics`;
    },
  },
  /**
   * `/api/analytics/principals`
   *
   * GET — returns per-principal usage aggregates enriched with identity data.
   *       BFF orchestrates inference gateway + identity service.
   *       Requires `platform:analytics:read` scope.
   *       Accepts optional `days` (7 | 30 | 90), `page`, `limit`, `sort_by`,
   *       and `order` params.
   */
  analyticsPrincipals: {
    GET: (params?: {
      days?: number;
      page?: number;
      limit?: number;
      sort_by?: string;
      order?: string;
    }): string => {
      const qs = new URLSearchParams();
      if (params?.days !== undefined) qs.set('days', String(params.days));
      if (params?.page !== undefined) qs.set('page', String(params.page));
      if (params?.limit !== undefined) qs.set('limit', String(params.limit));
      if (params?.sort_by !== undefined) qs.set('sort_by', params.sort_by);
      if (params?.order !== undefined) qs.set('order', params.order);
      const q = qs.toString();
      return q ? `${API_BASE}/analytics/principals?${q}` : `${API_BASE}/analytics/principals`;
    },
  },

  /**
   * `/api/analytics/started-by`
   *
   * GET — the usage of runs an integration's trigger started, per person its sender was matched
   *       to, over `days` (7 | 30 | 90). Requires `platform:analytics:read`.
   */
  analyticsStartedBy: {
    GET: (days: number): `${typeof API_BASE}/analytics/started-by?days=${number}` =>
      `${API_BASE}/analytics/started-by?days=${days}`,
  },

  /**
   * `/api/analytics/principals/{id}`
   *
   * GET — proxies to the Go inference gateway `GET /v1/analytics/principals/{id}`
   *       and returns the full usage breakdown (time-series, KPIs, cost-by-model —
   *       same shape as `/api/analytics/me`) for the specified principal. Backs the
   *       admin drill-down from a Principals table row. Requires `platform:analytics:read`
   *       scope. Accepts optional `days` (7 | 30 | 90) and `granularity` params.
   */
  analyticsPrincipalById: {
    GET: (id: string, params?: { days?: number; granularity?: string }): string => {
      const qs = new URLSearchParams();
      if (params?.days !== undefined) qs.set('days', String(params.days));
      if (params?.granularity) qs.set('granularity', params.granularity);
      const q = qs.toString();
      const path = `${API_BASE}/analytics/principals/${encodeURIComponent(id)}`;
      return q ? `${path}?${q}` : path;
    },
  },

  /**
   * `/api/agents/insights?period=24h|7d|30d|90d`
   *
   * GET: the Agents page rollups. Usage, model split, spend over time, budgets
   * and run outcomes for one window.
   */
  agentInsights: {
    window: (
      period: AgentInsightsPeriod,
    ): `${typeof API_BASE}/agents/insights?period=${AgentInsightsPeriod}` =>
      `${API_BASE}/agents/insights?period=${period}`,
  },

  agentTypes: {
    list: (): `${typeof API_BASE}/agents/types` => `${API_BASE}/agents/types`,
    create: (): `${typeof API_BASE}/agents/types` => `${API_BASE}/agents/types`,
    detail: (id: string): `${typeof API_BASE}/agents/types/${string}` =>
      `${API_BASE}/agents/types/${id}`,
    delete: (id: string): `${typeof API_BASE}/agents/types/${string}` =>
      `${API_BASE}/agents/types/${id}`,
    connectors: (): `${typeof API_BASE}/agents/connectors` => `${API_BASE}/agents/connectors`,
    mcpTools: (): `${typeof API_BASE}/agents/mcp-tools` => `${API_BASE}/agents/mcp-tools`,
    effectiveAccess: (id: string): `${typeof API_BASE}/agents/types/${string}/effective-access` =>
      `${API_BASE}/agents/types/${id}/effective-access`,
    /**
     * `/api/agents/types/effective-access`
     *
     * POST — resolves the effective-access view for a *draft* (unsaved)
     * connectivity config. Backs the Connectivity tab's live preview.
     */
    previewEffectiveAccess: (): `${typeof API_BASE}/agents/types/effective-access` =>
      `${API_BASE}/agents/types/effective-access`,
    /**
     * `/api/agents/types/overview/[slug]`
     *
     * GET: one agent's usage, spend, budget and run stats for one window. Powers
     *      the agent Overview.
     */
    overview: (
      slug: string,
      period: AgentInsightsPeriod,
    ): `${typeof API_BASE}/agents/types/overview/${string}?period=${AgentInsightsPeriod}` =>
      `${API_BASE}/agents/types/overview/${encodeURIComponent(slug)}?period=${period}`,
    /** GET: the agent's Graders with their standing over their window of graded runs. */
    graders: (id: string): `${typeof API_BASE}/agents/types/${string}/graders` =>
      `${API_BASE}/agents/types/${id}/graders`,
    /** GET: one Grader's standing, spec and its questions' failed and uncertain runs. */
    grader: (
      id: string,
      name: string,
    ): `${typeof API_BASE}/agents/types/${string}/graders/${string}` =>
      `${API_BASE}/agents/types/${id}/graders/${encodeURIComponent(name)}`,
    /**
     * `/api/agents/types/drafts`
     *
     * Agent type drafts — the builder's persistence. A draft is a saved form,
     * private to the caller; it holds no grant and provisions nothing
     * (docs/adr/2026-07-17-agent-builder.md §2).
     */
    drafts: (): `${typeof API_BASE}/agents/types/drafts` => `${API_BASE}/agents/types/drafts`,
    draft: (id: string): `${typeof API_BASE}/agents/types/drafts/${string}` =>
      `${API_BASE}/agents/types/drafts/${id}`,
  },

  /**
   * `/api/agents/environments`
   *
   * list/create — the tenant's environments (egress-host + connector bundles).
   * detail/delete — full-replace (PUT) or delete a single environment by ID.
   */
  environments: {
    list: (): `${typeof API_BASE}/agents/environments` => `${API_BASE}/agents/environments`,
    create: (): `${typeof API_BASE}/agents/environments` => `${API_BASE}/agents/environments`,
    detail: (id: string): `${typeof API_BASE}/agents/environments/${string}` =>
      `${API_BASE}/agents/environments/${id}`,
    delete: (id: string): `${typeof API_BASE}/agents/environments/${string}` =>
      `${API_BASE}/agents/environments/${id}`,
  },

  /**
   * Triggers feature — webhook sources, triggers, and delivery log. Served by the
   * identity binary via the BFF.
   */
  triggerSources: {
    list: (): `${typeof API_BASE}/trigger-sources` => `${API_BASE}/trigger-sources`,
    create: (): `${typeof API_BASE}/trigger-sources` => `${API_BASE}/trigger-sources`,
    detail: (id: string): `${typeof API_BASE}/trigger-sources/${string}` =>
      `${API_BASE}/trigger-sources/${id}`,
    delete: (id: string): `${typeof API_BASE}/trigger-sources/${string}` =>
      `${API_BASE}/trigger-sources/${id}`,
    eventTypes: (id: string): `${typeof API_BASE}/trigger-sources/${string}/event-types` =>
      `${API_BASE}/trigger-sources/${id}/event-types`,
  },

  /** Per-provider schema catalogue: event types, category, fields and sender roles. */
  triggerProviders: {
    eventTypes: (provider: string): `${typeof API_BASE}/trigger-providers/${string}/event-types` =>
      `${API_BASE}/trigger-providers/${encodeURIComponent(provider)}/event-types`,
    fields: (
      provider: string,
      eventType: string,
    ): `${typeof API_BASE}/trigger-providers/${string}/fields?event_type=${string}` =>
      `${API_BASE}/trigger-providers/${encodeURIComponent(provider)}/fields?event_type=${encodeURIComponent(eventType)}`,
  },
  /** A platform event type's fields, from its schema on kora-events. */
  eventTypes: {
    fields: (eventType: string): `${typeof API_BASE}/event-types/${string}/fields` =>
      `${API_BASE}/event-types/${encodeURIComponent(eventType)}/fields`,
  },
  triggers: {
    /** Triggers with their stats over `window`, optionally one agent's. */
    list: (opts: { agentTypeId?: string; window?: string } = {}): string => {
      const qs = new URLSearchParams();
      if (opts.agentTypeId) qs.set('agent_type_id', opts.agentTypeId);
      if (opts.window !== undefined) qs.set('window', opts.window);
      const q = qs.toString();
      return q === '' ? `${API_BASE}/triggers` : `${API_BASE}/triggers?${q}`;
    },
    create: (): `${typeof API_BASE}/triggers` => `${API_BASE}/triggers`,
    detail: (id: string): `${typeof API_BASE}/triggers/${string}` => `${API_BASE}/triggers/${id}`,
    delete: (id: string): `${typeof API_BASE}/triggers/${string}` => `${API_BASE}/triggers/${id}`,
    fire: (id: string): `${typeof API_BASE}/triggers/${string}/fire` =>
      `${API_BASE}/triggers/${id}/fire`,
    /** Agent types a routed trigger may name, each marked runnable for the caller. */
    routingCandidates: (): `${typeof API_BASE}/triggers/routing/candidates` =>
      `${API_BASE}/triggers/routing/candidates`,
    /** The platform event types an event trigger can listen for. */
    eventTypes: (): `${typeof API_BASE}/triggers/event-types` => `${API_BASE}/triggers/event-types`,
    /** Next fires for a cron expression, resolved by the scheduler itself. */
    schedulePreview: (): `${typeof API_BASE}/triggers/schedule-preview` =>
      `${API_BASE}/triggers/schedule-preview`,
  },

  triggerDeliveries: {
    /**
     * A page of deliveries, newest first. `triggerId` matches every delivery that reached the
     * trigger, and `status` its own outcome there; `agentTypeId` every delivery that reached one
     * of the agent's triggers. `senderUser` is `me` or a person's id, and keeps the deliveries
     * whose sender was matched to that person. `receivedAfter` bounds every page to the same
     * range. `cursor` is the previous page's `next_cursor`.
     */
    page: (opts: {
      triggerId?: string;
      agentTypeId?: string;
      status?: string;
      senderUser?: string;
      receivedAfter?: string;
      limit: number;
      cursor?: string;
    }): string => {
      const qs = new URLSearchParams({ limit: String(opts.limit) });
      if (opts.triggerId !== undefined) qs.set('trigger_id', opts.triggerId);
      if (opts.agentTypeId !== undefined) qs.set('agent_type_id', opts.agentTypeId);
      if (opts.status !== undefined) qs.set('status', opts.status);
      if (opts.senderUser !== undefined) qs.set('sender_user', opts.senderUser);
      if (opts.receivedAfter !== undefined) qs.set('received_after', opts.receivedAfter);
      if (opts.cursor !== undefined) qs.set('cursor', opts.cursor);
      return `${API_BASE}/trigger-deliveries?${qs.toString()}`;
    },
    /** One delivery by id, whatever its age. */
    get: (id: string): `${typeof API_BASE}/trigger-deliveries/${string}` =>
      `${API_BASE}/trigger-deliveries/${encodeURIComponent(id)}`,
    /** Replay a delivery. Answers with the NEW delivery's id. */
    redeliver: (id: string): `${typeof API_BASE}/trigger-deliveries/${string}/redeliver` =>
      `${API_BASE}/trigger-deliveries/${id}/redeliver`,
  },

  runs: {
    list: (): `${typeof API_BASE}/agents/runs` => `${API_BASE}/agents/runs`,
    /** The live run list: SSE with the list's filters, `after` resuming past a seq. */
    stream: (params: URLSearchParams): `${typeof API_BASE}/agents/runs/stream?${string}` =>
      `${API_BASE}/agents/runs/stream?${params.toString()}`,
    skillUsage: (params: URLSearchParams): `${typeof API_BASE}/agents/runs/skill-usage?${string}` =>
      `${API_BASE}/agents/runs/skill-usage?${params.toString()}`,
    /** Run stats across every agent the caller may read, for one window. */
    stats: (
      period: AgentInsightsPeriod,
    ): `${typeof API_BASE}/agents/runs/stats?period=${AgentInsightsPeriod}` =>
      `${API_BASE}/agents/runs/stats?period=${period}`,
    listForType: (typeId: string): `${typeof API_BASE}/agents/types/${string}/runs` =>
      `${API_BASE}/agents/types/${typeId}/runs`,
    start: (typeId: string): `${typeof API_BASE}/agents/types/${string}/runs` =>
      `${API_BASE}/agents/types/${typeId}/runs`,
    detail: (runId: string): `${typeof API_BASE}/agents/runs/${string}` =>
      `${API_BASE}/agents/runs/${runId}`,
    terminate: (runId: string): `${typeof API_BASE}/agents/runs/${string}` =>
      `${API_BASE}/agents/runs/${runId}`,
    messages: (runId: string): `${typeof API_BASE}/agents/runs/${string}/messages` =>
      `${API_BASE}/agents/runs/${runId}/messages`,
    events: (runId: string): `${typeof API_BASE}/agents/runs/${string}/events` =>
      `${API_BASE}/agents/runs/${runId}/events`,
    /** GET: the run's grade per Grader; none until the run has ended. */
    grades: (runId: string): `${typeof API_BASE}/agents/runs/${string}/grades` =>
      `${API_BASE}/agents/runs/${runId}/grades`,
    /** GET: the runs of the run's link chain the caller may read, oldest first. */
    chain: (runId: string): `${typeof API_BASE}/agents/runs/${string}/chain` =>
      `${API_BASE}/agents/runs/${encodeURIComponent(runId)}/chain`,
  },

  /**
   * `/api/usage/budget`
   *
   * GET — returns the caller's current monthly budget status (spend vs limit).
   *       Returns `{ monthly_budget_usd, current_spend_usd, spend_limit_reached, has_limit }`.
   */
  usageBudget: {
    GET: (): `${typeof API_BASE}/usage/budget` => `${API_BASE}/usage/budget`,
  },

  /**
   * `/api/catalog/pricing`
   *
   * GET — returns all model_pricing rows with synced, override, and effective
   *       price columns. Requires `platform:catalog:read` scope.
   */
  catalogPricing: {
    GET: (): `${typeof API_BASE}/catalog/pricing` => `${API_BASE}/catalog/pricing`,
  },

  /**
   * `/api/catalog/pricing/[provider]/[modelId]/override`
   *
   * PUT    — set one or more pricing override columns for a provider/model pair.
   * DELETE — clear all pricing overrides (revert to synced prices).
   */
  catalogPricingOverride: {
    PUT: (
      provider: string,
      modelId: string,
    ): `${typeof API_BASE}/catalog/pricing/${string}/${string}/override` =>
      `${API_BASE}/catalog/pricing/${encodeURIComponent(provider)}/${encodeURIComponent(modelId)}/override`,
    DELETE: (
      provider: string,
      modelId: string,
    ): `${typeof API_BASE}/catalog/pricing/${string}/${string}/override` =>
      `${API_BASE}/catalog/pricing/${encodeURIComponent(provider)}/${encodeURIComponent(modelId)}/override`,
  },

  /** The event history and its live stream, served by kora-events. Filters repeat. */
  events: {
    page: (params: URLSearchParams): `${typeof API_BASE}/events?${string}` =>
      `${API_BASE}/events?${params.toString()}`,
    stream: (params: URLSearchParams): `${typeof API_BASE}/events/stream?${string}` =>
      `${API_BASE}/events/stream?${params.toString()}`,
  },

  /** The declared integrations, one integration, and its tenant members with their link state. */
  integrations: {
    list: (): `${typeof API_BASE}/integrations` => `${API_BASE}/integrations`,
    detail: (name: string): `${typeof API_BASE}/integrations/${string}` =>
      `${API_BASE}/integrations/${encodeURIComponent(name)}`,
    /** One page of members. An empty `search` or `state` is left out. */
    members: (
      name: string,
      query: { search: string; state: string; page: number },
    ): `${typeof API_BASE}/integrations/${string}/members?${string}` => {
      const qs = new URLSearchParams({ page: String(query.page) });
      if (query.search) qs.set('search', query.search);
      if (query.state) qs.set('state', query.state);
      return `${API_BASE}/integrations/${encodeURIComponent(name)}/members?${qs.toString()}`;
    },
    /** DELETE removes the signed-in person's link. */
    link: (name: string): `${typeof API_BASE}/integrations/${string}/link` =>
      `${API_BASE}/integrations/${encodeURIComponent(name)}/link`,
    /** POST starts linking and returns the outside system's sign-in URL. */
    linkStart: (name: string): `${typeof API_BASE}/integrations/${string}/link/start` =>
      `${API_BASE}/integrations/${encodeURIComponent(name)}/link/start`,
  },

  /** The signed-in person's linked accounts, and the route an outside sign-in returns to. */
  integrationLinks: {
    list: (): `${typeof API_BASE}/integration-links` => `${API_BASE}/integration-links`,
    callback: (): `${typeof API_BASE}/integration-links/callback` =>
      `${API_BASE}/integration-links/callback`,
  },

  /**
   * `/api/skills`
   *
   * GET: one page of the Skills overview, in title order.
   */

  skills: {
    GET: (params: {
      marketplace: string;
      favourites: boolean;
      search: string;
      page: number;
    }): `${typeof API_BASE}/skills?${string}` => {
      const qs = new URLSearchParams({ page: String(params.page) });
      if (params.favourites) qs.set('favourites', '1');
      else if (params.marketplace) qs.set('marketplace', params.marketplace);
      if (params.search) qs.set('search', params.search);
      return `${API_BASE}/skills?${qs.toString()}`;
    },
  },

  /**
   * `/api/skills/file`
   *
   * GET: one supporting file of a skill, loaded when the user selects it.
   */
  skillFile: {
    GET: (params: {
      marketplace: string;
      path: string;
      file: string;
    }): `${typeof API_BASE}/skills/file?${string}` =>
      `${API_BASE}/skills/file?${new URLSearchParams(params).toString()}`,
  },

  /**
   * `/api/skills/bundles`
   *
   * GET: the tenant's skill bundles, each with the number of agents it is assigned to.
   * POST: create a bundle.
   */
  skillBundles: {
    GET: (): `${typeof API_BASE}/skills/bundles` => `${API_BASE}/skills/bundles`,
    POST: (): `${typeof API_BASE}/skills/bundles` => `${API_BASE}/skills/bundles`,
  },

  /**
   * `/api/skills/bundles/:slug`
   *
   * PATCH: change a bundle. DELETE: delete it.
   */
  skillBundle: {
    PATCH: (slug: string): `${typeof API_BASE}/skills/bundles/${string}` =>
      `${API_BASE}/skills/bundles/${encodeURIComponent(slug)}`,
    DELETE: (slug: string): `${typeof API_BASE}/skills/bundles/${string}` =>
      `${API_BASE}/skills/bundles/${encodeURIComponent(slug)}`,
  },
} as const;

/**
 * The union of all BFF API route path strings producible by `ApiRoute`.
 *
 * Use this type when you need to accept or store an API route value outside
 * of a direct `ApiRoute.*.*()` call.
 */
export type ApiRoutePath =
  | ReturnType<(typeof ApiRoute)['health']['GET']>
  | ReturnType<(typeof ApiRoute)['identityHealth']['GET']>
  | ReturnType<(typeof ApiRoute)['identityUsers']['GET']>
  | ReturnType<(typeof ApiRoute)['logout']['POST']>
  | ReturnType<(typeof ApiRoute)['session']['POST']>
  | ReturnType<(typeof ApiRoute)['session']['GET']>
  | ReturnType<(typeof ApiRoute)['discover']['PATH']>
  | `${typeof AUTH_BASE}/discover?email=${string}`
  | ReturnType<(typeof ApiRoute)['models']['GET']>
  | ReturnType<(typeof ApiRoute)['policyStats']['GET']>
  | ReturnType<(typeof ApiRoute)['policyGrants']['GET']>
  | ReturnType<(typeof ApiRoute)['policyGrants']['POST']>
  | ReturnType<(typeof ApiRoute)['policyGrant']['DELETE']>
  | ReturnType<(typeof ApiRoute)['policyRoles']['GET']>
  | ReturnType<(typeof ApiRoute)['policyRoles']['PUT']>
  | ReturnType<(typeof ApiRoute)['policyRole']['DELETE']>
  | ReturnType<(typeof ApiRoute)['policyVocabulary']['GET']>
  | ReturnType<(typeof ApiRoute)['policyRoutes']['GET']>
  | ReturnType<(typeof ApiRoute)['policyExplain']['GET']>
  | ReturnType<(typeof ApiRoute)['policySimulate']['POST']>
  | ReturnType<(typeof ApiRoute)['usage']['GET']>
  | ReturnType<(typeof ApiRoute)['events']['page']>
  | ReturnType<(typeof ApiRoute)['events']['stream']>
  | ReturnType<(typeof ApiRoute)['integrations']['list']>
  | ReturnType<(typeof ApiRoute)['integrations']['detail']>
  | ReturnType<(typeof ApiRoute)['integrations']['members']>
  | ReturnType<(typeof ApiRoute)['integrations']['link']>
  | ReturnType<(typeof ApiRoute)['integrations']['linkStart']>
  | ReturnType<(typeof ApiRoute)['integrationLinks']['list']>
  | ReturnType<(typeof ApiRoute)['integrationLinks']['callback']>
  | ReturnType<(typeof ApiRoute)['skills']['GET']>
  | ReturnType<(typeof ApiRoute)['skillFile']['GET']>
  | ReturnType<(typeof ApiRoute)['skillBundles']['GET']>
  | ReturnType<(typeof ApiRoute)['skillBundle']['PATCH']>
  | ReturnType<(typeof ApiRoute)['usageBudget']['GET']>
  | ReturnType<(typeof ApiRoute)['catalogPricing']['GET']>
  | ReturnType<(typeof ApiRoute)['catalogPricingOverride']['PUT']>
  | ReturnType<(typeof ApiRoute)['catalogPricingOverride']['DELETE']>
  | ReturnType<(typeof ApiRoute)['agentTypes']['list']>
  | ReturnType<(typeof ApiRoute)['agentTypes']['create']>
  | ReturnType<(typeof ApiRoute)['agentTypes']['detail']>
  | ReturnType<(typeof ApiRoute)['agentTypes']['delete']>
  | ReturnType<(typeof ApiRoute)['agentTypes']['effectiveAccess']>
  | ReturnType<(typeof ApiRoute)['agentTypes']['previewEffectiveAccess']>
  | ReturnType<(typeof ApiRoute)['agentTypes']['overview']>
  | ReturnType<(typeof ApiRoute)['agentTypes']['graders']>
  | ReturnType<(typeof ApiRoute)['agentTypes']['grader']>
  | ReturnType<(typeof ApiRoute)['environments']['list']>
  | ReturnType<(typeof ApiRoute)['environments']['create']>
  | ReturnType<(typeof ApiRoute)['environments']['detail']>
  | ReturnType<(typeof ApiRoute)['environments']['delete']>
  | ReturnType<(typeof ApiRoute)['runs']['list']>
  | ReturnType<(typeof ApiRoute)['runs']['stream']>
  | ReturnType<(typeof ApiRoute)['runs']['listForType']>
  | ReturnType<(typeof ApiRoute)['runs']['stats']>
  | ReturnType<(typeof ApiRoute)['runs']['start']>
  | ReturnType<(typeof ApiRoute)['runs']['detail']>
  | ReturnType<(typeof ApiRoute)['runs']['terminate']>
  | ReturnType<(typeof ApiRoute)['runs']['messages']>
  | ReturnType<(typeof ApiRoute)['runs']['events']>
  | ReturnType<(typeof ApiRoute)['runs']['grades']>
  | string; // analyticsMe, analytics, analyticsPrincipals, analyticsPrincipalById include dynamic query strings
