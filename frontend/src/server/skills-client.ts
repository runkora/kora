import 'server-only';

import type {
  CreateBundleRequest,
  MarketplaceList,
  Skill,
  SkillBundle,
  SkillBundleList,
  SkillFile,
  SkillsPage,
  UpdateBundleRequest,
} from '@runkora/shared/api';
import { config } from '@runkora/server/config';
import { ApiError } from './api-error';

const UPSTREAM_TIMEOUT_MS = 10_000;

/** skills-service takes the tenant from the forwarded session token. */
async function request<T>(
  path: string,
  accessToken: string,
  init: { method?: 'POST' | 'PATCH' | 'DELETE'; body?: unknown } = {},
): Promise<T> {
  const response = await fetch(`${config.skillsServiceUrl}${path}`, {
    method: init.method ?? 'GET',
    headers: {
      Accept: 'application/json',
      Authorization: `Bearer ${accessToken}`,
      ...(init.body === undefined ? {} : { 'Content-Type': 'application/json' }),
    },
    body: init.body === undefined ? undefined : JSON.stringify(init.body),
    cache: 'no-store',
    signal: AbortSignal.timeout(UPSTREAM_TIMEOUT_MS),
  });

  if (!response.ok) {
    const err = (await response.json().catch(() => ({}))) as { code?: string; message?: string };
    throw new ApiError(response.status, err.code ?? 'UNKNOWN', err.message ?? response.statusText);
  }

  // DELETE answers 204 with no body.
  if (response.status === 204) return undefined as T;
  return (await response.json()) as T;
}

/**
 * Encodes one URL path segment, refusing empty, '.' and '..' as not found. encodeURIComponent keeps
 * dot segments, and fetch would resolve them out of the route with the user's token.
 */
function segment(value: string): string {
  if (value === '' || value === '.' || value === '..') {
    throw new ApiError(404, 'not_found', 'Not found.');
  }
  return encodeURIComponent(value);
}

/** GET /marketplaces */
export function fetchMarketplaces(accessToken: string): Promise<MarketplaceList> {
  return request<MarketplaceList>('/marketplaces', accessToken);
}

/** What one page of GET /marketplaces/skills asks for. No marketplace and no keys means every Marketplace. */
export interface SkillsQuery {
  marketplace: string;
  keys: string[];
  search: string;
  offset: number;
  limit: number;
}

/** GET /marketplaces/skills: one page of skills in title order. */
export async function fetchSkills(accessToken: string, page: SkillsQuery): Promise<SkillsPage> {
  const query = new URLSearchParams({ offset: String(page.offset), limit: String(page.limit) });
  if (page.marketplace) query.set('marketplace', page.marketplace);
  // One parameter per key: a path may hold a comma.
  page.keys.forEach((key) => query.append('keys', key));
  if (page.search) query.set('search', page.search);
  return request<SkillsPage>(`/marketplaces/skills?${query.toString()}`, accessToken);
}

function skillPath(slug: string, path: string): string {
  return `/marketplaces/${segment(slug)}/skills/${path.split('/').map(segment).join('/')}`;
}

/** GET /marketplaces/{slug}/skills/{path}: SKILL.md and the list of other files. */
export async function fetchSkill(accessToken: string, slug: string, path: string): Promise<Skill> {
  return request<Skill>(skillPath(slug, path), accessToken);
}

/** GET /marketplaces/{slug}/skills/{path}?file=: one supporting file, held to the same segment rules. */
export async function fetchSkillFile(
  accessToken: string,
  slug: string,
  path: string,
  file: string,
): Promise<SkillFile> {
  file.split('/').forEach(segment);
  const query = new URLSearchParams({ file });
  return request<SkillFile>(`${skillPath(slug, path)}?${query.toString()}`, accessToken);
}

/** GET /bundles: the tenant's skill bundles with their skills. */
export function fetchBundles(accessToken: string): Promise<SkillBundleList> {
  return request<SkillBundleList>('/bundles', accessToken);
}

/** GET /bundles/{slug} */
export async function fetchBundle(accessToken: string, slug: string): Promise<SkillBundle> {
  return request<SkillBundle>(`/bundles/${segment(slug)}`, accessToken);
}

/** POST /bundles: needs skills:bundles:write. */
export function createBundle(accessToken: string, body: CreateBundleRequest): Promise<SkillBundle> {
  return request<SkillBundle>('/bundles', accessToken, { method: 'POST', body });
}

/** PATCH /bundles/{slug}: a bundle declared in git answers 409. */
export async function updateBundle(
  accessToken: string,
  slug: string,
  body: UpdateBundleRequest,
): Promise<SkillBundle> {
  return request<SkillBundle>(`/bundles/${segment(slug)}`, accessToken, { method: 'PATCH', body });
}

/** DELETE /bundles/{slug} */
export async function deleteBundle(accessToken: string, slug: string): Promise<void> {
  return request<void>(`/bundles/${segment(slug)}`, accessToken, { method: 'DELETE' });
}
