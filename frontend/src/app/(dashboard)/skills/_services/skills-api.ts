// Client-side fetch helpers for the /api/skills BFF routes. Never calls skills-service directly.

import { ApiRoute } from '@runkora/lib/routing/api-routes';
import type {
  CreateBundleRequest,
  SkillBundle,
  SkillFile,
  SkillUsageResponse,
  SkillsPage,
  UpdateBundleRequest,
} from '@runkora/shared/api';
import type {
  HistoryQuery,
  SkillHistoryQuery,
  SkillUsageWindow,
  UsageLoader,
  UsageWindow,
} from '../_components/usage-types';
import type { BundleRow, SkillsBrowse, SkillsLoadError } from '../_types';

export type FetchResult<T> = { data: T; error: null } | { data: null; error: SkillsLoadError };

/** Never throws; an aborted request returns an error the caller ignores. */
async function getData<T>(
  url: string,
  signal?: AbortSignal,
  init: { method?: 'POST' | 'PATCH' | 'DELETE'; body?: unknown } = {},
): Promise<FetchResult<T>> {
  try {
    const res = await fetch(url, {
      cache: 'no-store',
      signal,
      method: init.method ?? 'GET',
      ...(init.body === undefined
        ? {}
        : { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(init.body) }),
    });
    // A delete answers 204 with no body.
    if (res.status === 204) return { data: null as T, error: null };
    const body = (await res.json().catch(() => ({}))) as { data?: T; message?: string };
    if (res.ok && body.data) return { data: body.data, error: null };
    return {
      data: null,
      error: { status: res.status, message: body.message ?? `Request failed (${res.status})` },
    };
  } catch {
    return { data: null, error: { status: 0, message: 'Could not reach the server. Try again.' } };
  }
}

/** Fetches one page of the overview. */
export function fetchSkills(
  browse: SkillsBrowse,
  signal: AbortSignal,
): Promise<FetchResult<SkillsPage>> {
  return getData(ApiRoute.skills.GET(browse), signal);
}

/** Fetches one supporting file of a skill. */
export function fetchSkillFile(
  file: { marketplace: string; path: string; file: string },
  signal: AbortSignal,
): Promise<FetchResult<SkillFile>> {
  return getData(ApiRoute.skillFile.GET(file), signal);
}

/** The tenant's bundles with their agent counts. */
export function fetchBundles(): Promise<FetchResult<BundleRow[]>> {
  return getData(ApiRoute.skillBundles.GET());
}

export function createBundle(body: CreateBundleRequest): Promise<FetchResult<SkillBundle>> {
  return getData(ApiRoute.skillBundles.POST(), undefined, { method: 'POST', body });
}

export function updateBundle(
  slug: string,
  body: UpdateBundleRequest,
): Promise<FetchResult<SkillBundle>> {
  return getData(ApiRoute.skillBundle.PATCH(slug), undefined, { method: 'PATCH', body });
}

export function deleteBundle(slug: string): Promise<FetchResult<null>> {
  return getData(ApiRoute.skillBundle.DELETE(slug), undefined, { method: 'DELETE' });
}

const callsFilter: Record<string, string> = {
  'No invocations': 'none',
  'One invocation': 'one',
  'Multiple invocations': 'multiple',
  'Repeated skill': 'repeated',
  Used: 'used',
  'No use recorded': 'unused',
  'Not delivered': 'undelivered',
  Untracked: 'untracked',
};

export function bundleUsage(slug: string): UsageLoader<HistoryQuery, UsageWindow> {
  return async (period, filters, signal) => {
    const params = new URLSearchParams({
      bundle: slug,
      period,
      page: String(filters.page),
      sort: filters.sort,
      dir: filters.dir,
    });
    if (filters.query.trim()) params.set('q', filters.query.trim());
    for (const agent of filters.agents) params.append('agent', agent);
    for (const skill of filters.skills) params.append('skill', skill);
    for (const option of filters.invocations) params.append('calls', callsFilter[option]!);
    const result = await getData<SkillUsageResponse>(ApiRoute.runs.skillUsage(params), signal);
    if (result.error) return result.error.status;
    return {
      ...result.data,
      runs: result.data.runs.map((run) => ({ ...run, agentSlug: run.agent_slug })),
    };
  };
}

export function skillUsage(
  marketplace: string,
  path: string,
): UsageLoader<SkillHistoryQuery, SkillUsageWindow> {
  return async (period, filters, signal) => {
    const params = new URLSearchParams({ marketplace, path, period, page: String(filters.page) });
    if (filters.query.trim()) params.set('q', filters.query.trim());
    if (filters.agent) params.set('agent', filters.agent);
    if (filters.bundle) params.set('in_bundle', filters.bundle);
    if (filters.outcome !== 'All runs') params.set('calls', callsFilter[filters.outcome]!);
    const result = await getData<SkillUsageResponse>(ApiRoute.runs.skillUsage(params), signal);
    if (result.error) return result.error.status;
    return {
      ...result.data,
      runs: result.data.runs.map((run) => ({
        ...run,
        agentSlug: run.agent_slug,
        name: run.name || path.split('/').pop()!,
        marketplace: run.marketplace || marketplace,
        title: run.title || run.id,
      })),
    };
  };
}
