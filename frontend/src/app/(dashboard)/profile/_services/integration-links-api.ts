// Client-side helpers for the linked accounts BFF routes. Never calls identity directly.

import { ApiRoute } from '@runkora/lib/routing/api-routes';
import type { IntegrationLink } from '@runkora/shared/api';

/** A failed call: the HTTP status (0 when the server was not reached) and the backend's error code. */
export interface LinkError {
  status: number;
  code?: string;
}

export type LinkResult<T> = { data: T; error: null } | { data: null; error: LinkError };

/** Never throws. `data` is the body's `data`, or null for an answer with no body. */
async function call<T>(url: string, init: RequestInit): Promise<LinkResult<T | null>> {
  try {
    const res = await fetch(url, { cache: 'no-store', ...init });
    const body = (await res.json().catch(() => ({}))) as { data?: T; code?: string };
    if (!res.ok) return { data: null, error: { status: res.status, code: body.code } };
    return { data: body.data ?? null, error: null };
  } catch {
    return { data: null, error: { status: 0 } };
  }
}

export async function fetchIntegrationLinks(
  signal?: AbortSignal,
): Promise<LinkResult<IntegrationLink[]>> {
  const result = await call<IntegrationLink[]>(ApiRoute.integrationLinks.list(), { signal });
  if (result.error) return result;
  return { data: result.data ?? [], error: null };
}

/** Starts a link and returns the outside system's sign-in URL. */
export async function startIntegrationLink(integration: string): Promise<LinkResult<string>> {
  const result = await call<{ authorize_url?: string }>(
    ApiRoute.integrations.linkStart(integration),
    {
      method: 'POST',
    },
  );
  if (result.error) return result;
  const url = result.data?.authorize_url;
  return url ? { data: url, error: null } : { data: null, error: { status: 502 } };
}

export async function removeIntegrationLink(integration: string): Promise<LinkError | null> {
  const result = await call<never>(ApiRoute.integrations.link(integration), { method: 'DELETE' });
  return result.error;
}
