import 'server-only';
import { config } from '@runkora/server/config';
import { ApiError } from './client';
import type {
  SchedulePreviewResponse,
  Trigger,
  TriggerCreateRequest,
  TriggerDelivery,
  TriggerDeliveryPage,
  TenantTriggerStats,
  TriggerEventTypes,
  TriggerList,
  TriggerField,
  TriggerFireRequest,
  TriggerFireResponse,
  TriggerRoutingCandidate,
  TriggerUpdateRequest,
  WebhookSource,
  WebhookSourceCreateRequest,
  WebhookSourceResponse,
  WebhookSourceUpdateRequest,
} from '@runkora/shared/api';

// ---------------------------------------------------------------------------
// Core fetch helper
// ---------------------------------------------------------------------------

const UPSTREAM_TIMEOUT_MS = 10_000;

/**
 * The Triggers feature is served by kora-triggers, the platform's front door for
 * starting work. It is separate from identity so that unauthenticated,
 * internet-reachable webhook ingestion does not share a process with the token
 * authority; identity still mints each trigger's SERVICE token over the mesh.
 * We forward the session token; results are tenant-scoped from the token.
 * See docs/adr/2026-06-20-extended-trigger-types.md.
 */
async function request<T>(
  path: string,
  accessToken: string,
  options: { method?: string; body?: unknown } = {},
): Promise<T | undefined> {
  const { method = 'GET', body } = options;
  const url = `${config.koraTriggersUrl}/${path.replace(/^\//, '')}`;

  const response = await fetch(url, {
    method,
    headers: {
      ...(body !== undefined ? { 'Content-Type': 'application/json' } : {}),
      Accept: 'application/json',
      Authorization: `Bearer ${accessToken}`,
    },
    body: body !== undefined ? JSON.stringify(body) : undefined,
    cache: 'no-store',
    signal: AbortSignal.timeout(UPSTREAM_TIMEOUT_MS),
  });

  if (!response.ok) {
    const errJson = await response.json().catch(() => ({}));
    const err = errJson as { code?: string; message?: string; details?: Record<string, unknown> };
    throw new ApiError(
      response.status,
      err.code ?? 'UNKNOWN',
      err.message ?? response.statusText,
      err.details,
    );
  }

  if (response.status === 204 || response.headers.get('Content-Length') === '0') {
    return undefined;
  }

  return (await response.json()) as T;
}

// ---------------------------------------------------------------------------
// Sources
// ---------------------------------------------------------------------------

export async function listSources(accessToken: string): Promise<WebhookSource[]> {
  const body = await request<{ sources?: WebhookSource[] }>('/trigger-sources', accessToken);
  return body?.sources ?? [];
}

export async function createSource(
  accessToken: string,
  payload: WebhookSourceCreateRequest,
): Promise<WebhookSourceResponse | undefined> {
  return request<WebhookSourceResponse>('/trigger-sources', accessToken, {
    method: 'POST',
    body: payload,
  });
}

export async function updateSource(
  accessToken: string,
  id: string,
  payload: WebhookSourceUpdateRequest,
): Promise<WebhookSourceResponse | undefined> {
  return request<WebhookSourceResponse>(`/trigger-sources/${id}`, accessToken, {
    method: 'PATCH',
    body: payload,
  });
}

export async function deleteSource(accessToken: string, id: string): Promise<void> {
  await request<void>(`/trigger-sources/${id}`, accessToken, { method: 'DELETE' });
}

// GET /api/v1/trigger-sources/{id}/event-types: the provider's declared event
// types, the ones this source has sent, the source's category and, when the
// provider identifies senders, the roles a sender restriction may name.
export async function sourceEventTypes(
  accessToken: string,
  id: string,
): Promise<TriggerEventTypes> {
  const body = await request<TriggerEventTypes>(`/trigger-sources/${id}/event-types`, accessToken);
  return { ...eventTypesFrom(body), observed: body?.observed ?? [] };
}

// GET /api/v1/trigger-providers/{provider}/event-types: the event types in the
// provider's schema, its category and, when it identifies senders, the roles
// a sender restriction may name.
export async function providerEventTypes(
  accessToken: string,
  provider: string,
): Promise<TriggerEventTypes> {
  const body = await request<TriggerEventTypes>(
    `/trigger-providers/${encodeURIComponent(provider)}/event-types`,
    accessToken,
  );
  return eventTypesFrom(body);
}

// Senders stays absent when the backend omits it: absence is how the API says
// the provider identifies no sender.
function eventTypesFrom(body: TriggerEventTypes | undefined): TriggerEventTypes {
  return {
    declared: body?.declared ?? [],
    category: body?.category ?? 'webhook',
    ...(body?.senders !== undefined && { senders: { roles: body.senders.roles ?? [] } }),
  };
}

// GET /api/v1/trigger-providers/{provider}/fields: one event type's fields,
// from the provider's schema.
export async function providerFields(
  accessToken: string,
  provider: string,
  eventType: string,
): Promise<TriggerField[]> {
  const q = new URLSearchParams({ event_type: eventType }).toString();
  const body = await request<{ fields?: TriggerField[] }>(
    `/trigger-providers/${encodeURIComponent(provider)}/fields?${q}`,
    accessToken,
  );
  return body?.fields ?? [];
}

// ---------------------------------------------------------------------------
// Triggers
// ---------------------------------------------------------------------------

// GET /api/v1/triggers: each trigger carries its stats, and the tenant's stats
// sit beside the list.
export async function listTriggers(
  accessToken: string,
  opts: { agentTypeId?: string; window?: string } = {},
): Promise<TriggerList> {
  const qs = new URLSearchParams();
  if (opts.agentTypeId) qs.set('agent_type_id', opts.agentTypeId);
  if (opts.window !== undefined) qs.set('window', opts.window);
  const q = qs.toString();
  const body = await request<{ triggers?: Trigger[]; stats?: TenantTriggerStats }>(
    `/triggers${q ? `?${q}` : ''}`,
    accessToken,
  );
  return { triggers: body?.triggers ?? [], stats: body?.stats ?? null };
}

export async function createTrigger(
  accessToken: string,
  payload: TriggerCreateRequest,
): Promise<Trigger | undefined> {
  return request<Trigger>('/triggers', accessToken, { method: 'POST', body: payload });
}

export async function updateTrigger(
  accessToken: string,
  id: string,
  payload: TriggerUpdateRequest,
): Promise<Trigger | undefined> {
  return request<Trigger>(`/triggers/${id}`, accessToken, {
    method: 'PATCH',
    body: payload,
  });
}

// GET /api/v1/triggers/event-types: the platform event types an event trigger can listen for.
export async function listPlatformEventTypes(accessToken: string): Promise<string[]> {
  const body = await request<{ event_types?: string[] }>('/triggers/event-types', accessToken);
  return body?.event_types ?? [];
}

// GET /api/v1/triggers/routing/candidates: the agent types a routed trigger may
// name, each marked runnable against the caller's own claims.
export async function listRoutingCandidates(
  accessToken: string,
): Promise<TriggerRoutingCandidate[]> {
  const body = await request<{ agent_types?: TriggerRoutingCandidate[] }>(
    '/triggers/routing/candidates',
    accessToken,
  );
  return body?.agent_types ?? [];
}

export async function deleteTrigger(accessToken: string, id: string): Promise<void> {
  await request<void>(`/triggers/${id}`, accessToken, { method: 'DELETE' });
}

// POST /api/v1/trigger-fires/:id — fire a manual trigger. The run executes
// under the trigger's own SERVICE principal, not the caller's identity.
export async function fireTrigger(
  accessToken: string,
  id: string,
  payload: TriggerFireRequest,
): Promise<TriggerFireResponse | undefined> {
  return request<TriggerFireResponse>(`/trigger-fires/${id}`, accessToken, {
    method: 'POST',
    body: payload,
  });
}

// ---------------------------------------------------------------------------
// Deliveries
// ---------------------------------------------------------------------------

/**
 * Response to POST /api/v1/trigger-deliveries/:id/redeliver.
 *
 * A replay is a new arrival that names the one it replays, so the caller gets a
 * new id to follow. The original is never touched.
 */
export interface RedeliverResponse {
  delivery_id: string;
  redelivery_of: string;
}

// POST /api/v1/trigger-deliveries/:id/redeliver — replay a delivery (202).
export async function redeliverDelivery(
  accessToken: string,
  id: string,
): Promise<RedeliverResponse | undefined> {
  return request<RedeliverResponse>(`/trigger-deliveries/${id}/redeliver`, accessToken, {
    method: 'POST',
  });
}

// GET /api/v1/trigger-deliveries/:id: one delivery, whatever its age.
export async function getDelivery(
  accessToken: string,
  id: string,
): Promise<TriggerDelivery | undefined> {
  return request<TriggerDelivery>(`/trigger-deliveries/${encodeURIComponent(id)}`, accessToken);
}

// ---------------------------------------------------------------------------
// Schedule preview
// ---------------------------------------------------------------------------

// POST /api/v1/triggers/schedule-preview — the next few fires for a cron
// expression, resolved by the same scheduler that will run it.
export async function schedulePreview(
  accessToken: string,
  payload: { cron_expression: string; timezone: string },
): Promise<SchedulePreviewResponse | undefined> {
  return request<SchedulePreviewResponse>('/triggers/schedule-preview', accessToken, {
    method: 'POST',
    body: { schedule_config: payload },
  });
}

// GET /api/v1/trigger-deliveries: one page, newest first. Pass the returned
// nextCursor back as cursor for the next page; null means the last page.
export async function listDeliveries(
  accessToken: string,
  opts: {
    sourceId?: string;
    triggerId?: string;
    agentTypeId?: string;
    status?: string;
    /** `me` or a person's id: only deliveries whose sender was matched to that person. */
    senderUser?: string;
    receivedAfter?: string;
    cursor?: string;
    limit?: number;
  } = {},
): Promise<TriggerDeliveryPage> {
  // The console never reads the full payload from a list row: the excerpt and
  // outcomes come back without it, and the body is most of a page's bytes.
  const params: Record<string, string | number | undefined> = {
    source_id: opts.sourceId,
    trigger_id: opts.triggerId,
    agent_type_id: opts.agentTypeId,
    status: opts.status,
    sender_user: opts.senderUser,
    received_after: opts.receivedAfter,
    cursor: opts.cursor,
    limit: opts.limit,
    omit_payload: 'true',
  };
  const qs = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value) qs.set(key, String(value));
  }
  const q = qs.toString();
  const body = await request<{ deliveries?: TriggerDelivery[]; next_cursor?: string }>(
    `/trigger-deliveries${q ? `?${q}` : ''}`,
    accessToken,
  );
  return { deliveries: body?.deliveries ?? [], next_cursor: body?.next_cursor ?? null };
}
