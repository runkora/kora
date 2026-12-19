import 'server-only';

import { ApiError, koraClient } from '@runkora/server/client';
import { APP_ROUTES } from '@runkora/lib/routing';
import type {
  IntegrationLink,
  IntegrationLinkCallbackResponse,
  IntegrationLinksResponse,
  StartIntegrationLinkResponse,
} from '@runkora/shared/api';

const auth = (accessToken: string) => ({ Authorization: `Bearer ${accessToken}` });

/** The caller's link state for each integration in the tenant that supports linking. */
export async function listIntegrationLinks(accessToken: string): Promise<IntegrationLink[]> {
  const data = await koraClient.get<IntegrationLinksResponse>(
    '/identity/integration-links',
    auth(accessToken),
  );
  return data?.links ?? [];
}

/** Starts a link and returns the outside system's sign-in URL. The sign-in comes back to Connected accounts. */
export async function startIntegrationLink(
  accessToken: string,
  integration: string,
): Promise<string> {
  const data = await koraClient.post<StartIntegrationLinkResponse>(
    `/identity/integration-links/${encodeURIComponent(integration)}/start`,
    { return_to: APP_ROUTES.connectedAccounts },
    auth(accessToken),
  );
  if (!data?.authorize_url) throw new ApiError(502, 'UPSTREAM_ERROR', 'no sign-in URL returned');
  return data.authorize_url;
}

/** Completes a link with the code and state the outside system sent back. */
export async function completeIntegrationLink(
  accessToken: string,
  code: string,
  state: string,
): Promise<IntegrationLinkCallbackResponse> {
  const data = await koraClient.post<IntegrationLinkCallbackResponse>(
    '/identity/integration-links/callback',
    { code, state },
    auth(accessToken),
  );
  if (!data) throw new ApiError(502, 'UPSTREAM_ERROR', 'empty link response');
  return data;
}

/** Removes the caller's link to one integration. */
export async function removeIntegrationLink(
  accessToken: string,
  integration: string,
): Promise<void> {
  await koraClient.delete(
    `/identity/integration-links/${encodeURIComponent(integration)}`,
    auth(accessToken),
  );
}
