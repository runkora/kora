import 'server-only';

import { agentsClient } from '@runkora/server/agents-client';
import { ApiError, koraClient } from '@runkora/server/client';
import type {
  Integration,
  IntegrationLinkCounts,
  IntegrationMember,
  IntegrationMembersResponse,
  IntegrationsResponse,
} from '@runkora/shared/api';
import type { IntegrationsList, IntegrationPeople } from '../_types';

// Identity caps a page of members at this size, as it does for users.
const MEMBERS_PAGE_LIMIT = 100;
const MEMBERS_MAX_PAGES = 100;

/**
 * The tenant's integrations from kora-agents, with the linked-people counts from
 * identity. The counts need `identity:users:read`; without them the list still
 * loads and `linkCounts` is null. A refused or failed list throws its ApiError.
 */
export async function loadIntegrations(accessToken: string): Promise<IntegrationsList> {
  const [list, linkCounts] = await Promise.all([
    agentsClient(accessToken).get<IntegrationsResponse>('/api/v1/integrations'),
    loadLinkCounts(accessToken),
  ]);
  return { integrations: list?.integrations ?? [], linkCounts };
}

async function loadLinkCounts(accessToken: string): Promise<IntegrationLinkCounts | null> {
  try {
    const counts = await koraClient.get<IntegrationLinkCounts>(
      '/identity/integration-link-counts',
      { Authorization: `Bearer ${accessToken}` },
    );
    return counts ?? null;
  } catch {
    // A refusal, an outage and a timeout all leave the list without its people column.
    return null;
  }
}

/** One integration. An unknown name throws a 404 ApiError. */
export async function loadIntegration(accessToken: string, name: string): Promise<Integration> {
  const integration = await agentsClient(accessToken).get<Integration>(
    `/api/v1/integrations/${encodeURIComponent(name)}`,
  );
  if (!integration) throw new ApiError(502, 'UPSTREAM_ERROR', 'empty integration response');
  return integration;
}

/**
 * Every tenant member with their link state for one integration. The People
 * table searches, filters and sorts in the browser, so this reads every page.
 */
export async function loadIntegrationPeople(
  accessToken: string,
  name: string,
): Promise<IntegrationPeople> {
  const members: IntegrationMember[] = [];
  let linked = 0;
  for (let page = 1; page <= MEMBERS_MAX_PAGES; page++) {
    const data = await koraClient.get<IntegrationMembersResponse>(
      `/identity/integrations/${encodeURIComponent(name)}/members?limit=${MEMBERS_PAGE_LIMIT}&page=${page}`,
      { Authorization: `Bearer ${accessToken}` },
    );
    members.push(...(data?.members ?? []));
    linked = data?.linked ?? linked;
    if (!data?.members?.length || members.length >= (data.total ?? 0)) break;
  }
  return { members, linked };
}
