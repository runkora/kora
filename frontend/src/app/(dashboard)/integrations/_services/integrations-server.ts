import 'server-only';

import { agentsClient } from '@runkora/server/agents-client';
import { ApiError, koraClient } from '@runkora/server/client';
import type {
  Integration,
  IntegrationLinkCounts,
  IntegrationMembersResponse,
  IntegrationsResponse,
} from '@runkora/shared/api';
import { MEMBERS_PAGE_SIZE } from '../_types';
import type { IntegrationsList, MembersQuery } from '../_types';

/**
 * The tenant's integrations from kora-agents, with the linked-people counts from
 * identity. The counts need `identity:users:read`; without them the list still
 * loads and `linkCounts` is null. A refused or failed list throws its ApiError.
 */
export async function loadIntegrations(accessToken: string): Promise<IntegrationsList> {
  const [list, linkCounts] = await Promise.all([
    loadIntegrationDirectory(accessToken),
    loadLinkCounts(accessToken),
  ]);
  return { integrations: list, linkCounts };
}

/** Read only the projected resources and their owners, without looking up people. */
export async function loadIntegrationDirectory(accessToken: string): Promise<Integration[]> {
  const list = await agentsClient(accessToken).get<IntegrationsResponse>('/api/v1/integrations');
  return list?.integrations ?? [];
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
 * One page of the tenant's members with their link state for one integration.
 * Identity does the search, the filter and the paging.
 */
export async function loadIntegrationMembers(
  accessToken: string,
  name: string,
  query: MembersQuery,
): Promise<IntegrationMembersResponse> {
  const params = new URLSearchParams({
    page: String(query.page),
    limit: String(MEMBERS_PAGE_SIZE),
  });
  if (query.search) params.set('search', query.search);
  if (query.state) params.set('state', query.state);
  const data = await koraClient.get<IntegrationMembersResponse>(
    `/identity/integrations/${encodeURIComponent(name)}/members?${params.toString()}`,
    { Authorization: `Bearer ${accessToken}` },
  );
  if (!data) throw new ApiError(502, 'UPSTREAM_ERROR', 'empty members response');
  return data;
}
