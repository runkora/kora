// Client-side fetch helpers for the /api/integrations BFF routes. Never calls a backend service directly.

import { ApiRoute } from '@runkora/lib/routing/api-routes';
import type { Integration, IntegrationMembersResponse } from '@runkora/shared/api';
import type { IntegrationsList, LoadError, MembersQuery } from '../_types';

export type FetchResult<T> = { data: T; error: null } | { data: null; error: LoadError };

/** Never throws; an aborted request returns an error the caller ignores. */
async function getData<T>(url: string, signal?: AbortSignal): Promise<FetchResult<T>> {
  try {
    const res = await fetch(url, { cache: 'no-store', signal });
    const body = (await res.json().catch(() => ({}))) as { data?: T };
    if (res.ok && body.data) return { data: body.data, error: null };
    return { data: null, error: { status: res.status } };
  } catch {
    return { data: null, error: { status: 0 } };
  }
}

/** The list has no name; the first argument keeps the shape `useLoad` calls. */
export function fetchIntegrations(
  _all: string,
  signal: AbortSignal,
): Promise<FetchResult<IntegrationsList>> {
  return getData(ApiRoute.integrations.list(), signal);
}

export function fetchIntegration(
  name: string,
  signal: AbortSignal,
): Promise<FetchResult<Integration>> {
  return getData(ApiRoute.integrations.detail(name), signal);
}

/** One page of the People table. */
export function fetchIntegrationMembers(
  name: string,
  query: MembersQuery,
  signal?: AbortSignal,
): Promise<FetchResult<IntegrationMembersResponse>> {
  return getData(ApiRoute.integrations.members(name, query), signal);
}
