/**
 * @tier 3 — events-scoped. The page's tabs and filters, the event catalog and the display
 * helpers for one event: its summary, tone, resource, principal and the links out of it.
 */

import type { EventPrincipalType, KoraEvent } from '@runkora/shared/api';

export type { EventPage, EventPrincipalType, EventRecord, KoraEvent } from '@runkora/shared/api';

export type EventTab =
  | 'all'
  | 'runs'
  | 'sandboxes'
  | 'agents'
  | 'environments'
  | 'triggers'
  | 'budgets'
  | 'identity'
  | 'policy'
  | 'declared';

/** Each tab and the `<domain>.<entity>` categories it lists. */
export const TABS: { value: EventTab; label: string; categories: string[] }[] = [
  { value: 'all', label: 'All', categories: [] },
  { value: 'runs', label: 'Runs', categories: ['agents.run'] },
  { value: 'sandboxes', label: 'Sandboxes', categories: ['agents.sandbox'] },
  { value: 'agents', label: 'Agents', categories: ['agents.agent'] },
  { value: 'environments', label: 'Environments', categories: ['agents.environment'] },
  {
    value: 'triggers',
    label: 'Triggers',
    categories: ['triggers.trigger', 'triggers.source', 'triggers.delivery', 'triggers.feedback'],
  },
  { value: 'budgets', label: 'Budgets', categories: ['inference.budget', 'policy.tenant_budget'] },
  {
    value: 'identity',
    label: 'Identity',
    categories: [
      'identity.session',
      'identity.pat',
      'identity.delegation',
      'identity.tenant',
      'identity.integration_link',
    ],
  },
  { value: 'policy', label: 'Policy', categories: ['policy.grant', 'policy.role'] },
  { value: 'declared', label: 'Declared', categories: ['declarative.resource'] },
];

export function tabCategories(tab: EventTab): string[] {
  return TABS.find((t) => t.value === tab)?.categories ?? [];
}

/** The `<domain>.<entity>` category of a type: `agents.run` for `agents.run.failed.v1`. */
export function categoryOf(type: string): string {
  return type.split('.').slice(0, 2).join('.');
}

/** The tab an event belongs to, for the detail's status strip. */
export function tabLabelOf(type: string): string {
  const category = categoryOf(type);
  return TABS.find((t) => t.categories.includes(category))?.label ?? category;
}

/** Events asked for on each page. Here, not in the hook, so the server page can read it. */
export const EVENT_PAGE_SIZE = 50;

/** What the page asks the API for. Every list matches any of its values. */
export interface EventFilters {
  tab: EventTab;
  types: string[];
  agents: string[];
  principals: string[];
  /** Search text; a search pauses live updates. */
  query: string;
  /** A resource link limits substring search results to this exact subject until the query changes. */
  exactSubject?: boolean;
}

export const NO_FILTERS: EventFilters = {
  tab: 'all',
  types: [],
  agents: [],
  principals: [],
  query: '',
  exactSubject: false,
};

/** Only the visible tab, search and actor filters can be seeded from a link. */
export function eventFiltersFromLink(
  params: Record<string, string | string[] | undefined>,
): EventFilters {
  const { tab, principal, q, subject } = params;
  const resource = typeof subject === 'string' ? subject.trim() : '';
  return {
    ...NO_FILTERS,
    tab: TABS.find((t) => t.value === tab)?.value ?? 'all',
    query: resource || (typeof q === 'string' ? q.trim() : ''),
    exactSubject: !!resource,
    principals: typeof principal === 'string' && principal.trim() ? [principal] : [],
  };
}

export function isFiltered(f: EventFilters): boolean {
  return (
    f.tab !== 'all' ||
    f.types.length > 0 ||
    f.agents.length > 0 ||
    f.principals.length > 0 ||
    f.query.trim() !== ''
  );
}

/** The filters as `GET /v1/events` and the stream take them. The stream ignores `q`. */
export function filterParams(f: EventFilters): URLSearchParams {
  const params = new URLSearchParams();
  tabCategories(f.tab).forEach((c) => params.append('category', c));
  f.types.forEach((t) => params.append('type', t));
  f.agents.forEach((a) => params.append('agent', a));
  f.principals.forEach((p) => params.append('principal', p));
  if (f.query.trim() !== '') params.set('q', f.query.trim());
  return params;
}

/** The type without its version suffix: `agents.run.failed`. */
export function bareType(type: string): string {
  return type.replace(/\.v\d+$/, '');
}

export type EventTone = 'error' | 'degraded' | 'healthy' | 'muted';

/** Failures read red, warnings amber, finished work green, everything else neutral. */
export function eventTone(type: string): EventTone {
  // Only a failed feedback write is recorded.
  if (bareType(type) === 'triggers.feedback.write') return 'error';
  const verb = bareType(type).split('.').pop() ?? '';
  if (['failed', 'denied', 'budget_exhausted', 'exceeded', 'autopaused', 'errored'].includes(verb))
    return 'error';
  if (['guardrail_warned', 'guardrail_paused', 'threshold_crossed', 'terminated'].includes(verb))
    return 'degraded';
  if (['completed', 'ready'].includes(verb)) return 'healthy';
  return 'muted';
}

const str = (v: unknown): string | undefined => (typeof v === 'string' && v !== '' ? v : undefined);

const ENTITY_NOUN: Record<string, string> = {
  'policy.grant': 'Grant',
  'policy.role': 'Role',
  'policy.tenant_budget': 'Tenant budget',
  'agents.agent': 'Agent',
  'agents.environment': 'Environment',
  'triggers.trigger': 'Trigger',
  'triggers.source': 'Source',
  'identity.integration_link': 'Account link',
};

/** One short sentence saying what happened, without the principal. */
export function eventSummary(e: KoraEvent): string {
  const bare = bareType(e.type);
  const entity = e.data.entity;
  const error = str(entity.error) ?? str(entity.reason);
  const name = str(entity.name);
  switch (bare) {
    case 'agents.run.created':
      return 'Run queued';
    case 'agents.run.placed':
      return 'Run placed on an agent pod';
    case 'agents.run.started':
      return 'Run started';
    case 'agents.run.resumed':
      return 'Run began a new turn';
    case 'agents.run.completed':
      return 'Run completed';
    case 'agents.run.failed':
      return error ? `Run failed: ${error}` : 'Run failed';
    case 'agents.run.budget_exhausted':
      return 'Budget ran out and stopped the run';
    case 'agents.run.terminated':
      return 'Run terminated';
    case 'agents.run.idle':
      return 'Run is waiting for input';
    case 'agents.run.interrupted':
      return 'Turn interrupted';
    case 'agents.run.errored':
      return error ? `Turn ended in an error: ${error}` : 'Turn ended in an error';
    case 'agents.run.guardrail_warned':
      return 'Loop guard warned the agent';
    case 'agents.run.guardrail_paused':
      return 'Loop guard paused the run';
    case 'agents.run.message_received':
      return 'Run received a message';
    case 'agents.run.summarized':
      return 'Run summary set';
    case 'agents.run.linked':
      return 'Run joined or updated its link chain';
    case 'agents.sandbox.created':
      return 'Sandbox provisioning';
    case 'agents.sandbox.replaced':
      return 'Sandbox replaced';
    case 'agents.sandbox.ready':
      return str(entity.egress) === 'skipped'
        ? 'Sandbox ready, egress check skipped'
        : 'Sandbox ready';
    case 'agents.sandbox.failed':
      return error ? `Sandbox failed: ${error}` : 'Sandbox failed to provision';
    case 'agents.sandbox.deleted':
      return 'Sandbox removed';
    case 'triggers.delivery.failed':
      return error
        ? `Delivery could not start its run: ${error}`
        : 'Delivery could not start its run';
    case 'triggers.delivery.denied':
      return 'Delivery refused for lack of permission';
    case 'triggers.trigger.autopaused':
      return `${name ?? 'Trigger'} paused itself after repeated failures`;
    case 'inference.budget.threshold_crossed':
      return `Budget passed ${String(entity.level ?? '')}% of its limit`;
    case 'inference.budget.exceeded':
      return 'Exhausted budget refused a request';
    case 'identity.session.created':
      return e.koraprincipaltype === 'AGENT' ? 'Agent session started' : 'Signed in';
    case 'identity.pat.created':
      return `Access token issued${name ? `: ${name}` : ''}`;
    case 'identity.pat.revoked':
      return `Access token revoked${name ? `: ${name}` : ''}`;
    case 'identity.pat.updated':
      return `Access token scopes changed${name ? `: ${name}` : ''}`;
    case 'identity.delegation.issued':
      return `Delegated to ${e.koraagent ?? 'an agent'}`;
    case 'identity.tenant.switched':
      // Each tenant records its own side of a switch, and neither names the other.
      return str(entity.direction) === 'in'
        ? 'Switched into this tenant'
        : 'Switched to another tenant';
    case 'declarative.resource.failed':
      return `Declared ${str(entity.kind) ?? 'resource'} not applied${name ? `: ${name}` : ''}`;
  }
  const verb = bare.split('.').pop() ?? '';
  const noun = ENTITY_NOUN[categoryOf(bare)] ?? 'Resource';
  const label = name ?? str(entity.slug) ?? str(entity.role);
  return `${noun} ${verb}${label ? `: ${label}` : ''}`;
}

const RESOURCE_KIND: Record<string, string> = {
  runs: 'Run',
  deliveries: 'Delivery',
  triggers: 'Trigger',
  sources: 'Source',
  budgets: 'Budget',
  sessions: 'Session',
  pats: 'Access token',
  delegations: 'Delegation',
  'integration-links': 'Account link',
  grants: 'Grant',
  roles: 'Role',
  tenant_budgets: 'Tenant budget',
  agents: 'Agent',
  environments: 'Environment',
  declared: 'Declared resource',
};

/** What the event concerns, from its subject: `runs/2b4e8c1d-…` reads as Run 2b4e8c1d. */
export function resourceOf(e: KoraEvent): { kind: string; label: string } {
  const [collection = '', ...rest] = e.subject.split('/');
  if (collection === 'runs' && rest[1] === 'sandbox')
    return { kind: 'Sandbox', label: shortId(rest[0] ?? '') };
  const kind = RESOURCE_KIND[collection] ?? collection;
  // The subject ends in the outside user id, which is not shown: the integration and the account's name stand for it.
  if (collection === 'integration-links') {
    const account = str(e.data.entity.external_display_name);
    return { kind, label: [rest[0] ?? '', account].filter(Boolean).join('/') };
  }
  const name = str(e.data.entity.name);
  return { kind, label: name ?? rest.map(shortId).join('/') };
}

/** The first block of a UUID. Other ids are already short. */
export function shortId(id: string): string {
  return id.length === 36 ? id.slice(0, 8) : id;
}

/** Outside user ids an event's entity carries. They are never shown, so every view leaves them out. */
const OUTSIDE_ID_FIELDS = new Set([
  'sender_external_id',
  'message_sender_external_id',
  'external_user_id',
]);

/**
 * The event as the page shows it: its entity and changed fields without outside user ids, and an
 * account link's subject without the outside user id it ends in.
 */
export function withoutOutsideIds(e: KoraEvent): KoraEvent {
  const entity = Object.fromEntries(
    Object.entries(e.data.entity).filter(([key]) => !OUTSIDE_ID_FIELDS.has(key)),
  );
  const changed = e.data.changed?.filter((key) => !OUTSIDE_ID_FIELDS.has(key));
  const [collection, integration] = e.subject.split('/');
  const subject =
    collection === 'integration-links' ? `integration-links/${integration ?? ''}` : e.subject;
  return {
    ...e,
    subject,
    data: { ...e.data, entity, ...(changed !== undefined && { changed }) },
  };
}

/** A person a run or delivery event names by id: who started it, and who sent a run its message. */
interface EventPerson {
  label: 'Started by' | 'From';
  userId: string;
}

/** The people a run or delivery event names. The principal of such an event is a trigger's token. */
export function eventPeople(e: KoraEvent): EventPerson[] {
  const category = categoryOf(e.type);
  if (category !== 'agents.run' && category !== 'triggers.delivery') return [];
  const started = str(e.data.entity.started_by_user_id);
  const sent = str(e.data.entity.message_sender_user_id);
  return [
    ...(started ? [{ label: 'Started by' as const, userId: started }] : []),
    ...(sent ? [{ label: 'From' as const, userId: sent }] : []),
  ];
}

/** The principal's display name, or its subject when the event carries none. */
export function principalName(e: KoraEvent): string {
  return e.koraprincipalname || e.koraprincipal;
}

/** The trigger ids an event names: its chain, and the trigger behind a run or delivery. */
export function triggerIdsOf(e: KoraEvent): string[] {
  const ids = [...(e.koratriggers ?? [])];
  const own = str(e.data.entity.trigger_id);
  if (own !== undefined && !ids.includes(own)) ids.push(own);
  if (e.subject.startsWith('triggers/')) {
    const id = e.subject.slice('triggers/'.length);
    if (!ids.includes(id)) ids.push(id);
  }
  return ids;
}

/** The delivery an event concerns or came from, if any. */
export function deliveryIdOf(e: KoraEvent): string | undefined {
  if (e.subject.startsWith('deliveries/')) return e.subject.slice('deliveries/'.length);
  return str(e.data.entity.delivery_id);
}

/** The absolute time, written as the Deliveries and Runs pages write it. */
export function formatUtc(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : `${d.toISOString().slice(0, 19).replace('T', ' ')} UTC`;
}

/** The trace id inside a W3C `traceparent`, or null when it is not 32 hex digits. */
export function traceIdOf(traceparent: string | undefined): string | null {
  const id = traceparent?.split('-')[1];
  return id !== undefined && /^[0-9a-f]{32}$/.test(id) ? id : null;
}

/** Fills the chart's trace URL template, or null when tracing has no UI configured. */
export function traceHref(template: string, traceId: string): string | null {
  return template === '' ? null : template.replaceAll('{trace_id}', () => traceId);
}

/** A principal or agent seen in the feed, for the column filter menus. */
export interface SeenPrincipal {
  subject: string;
  name: string;
  type: EventPrincipalType;
}
