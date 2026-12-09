import 'server-only';

import type {
  AgentType,
  Marketplace,
  RunsPage,
  Skill,
  SkillBundle,
  SkillFile,
  SkillsPage,
} from '@runkora/shared/api';
import { agentsClient } from '@runkora/server/agents-client';
import { ApiError } from '@runkora/server/api-error';
import { loadFailure, type Loaded } from '@runkora/server/load-failure';
import {
  fetchBundle,
  fetchBundles,
  fetchMarketplaces,
  fetchSkill,
  fetchSkillFile,
  fetchSkills,
} from '@runkora/server/skills-client';
import {
  PAGE_SIZE,
  SHOWN_BUNDLE_AGENTS,
  type BundleAgent,
  type BundleRow,
  type SkillsBrowse,
} from '../_types';

/**
 * The tenant's bundles, each with the number of agents the caller can see it assigned to. The
 * agent count is null when the agents cannot be read; the bundles still load.
 */
export async function loadBundles(accessToken: string): Promise<Loaded<BundleRow[]>> {
  const [bundles, agents] = await Promise.allSettled([
    fetchBundles(accessToken),
    agentsClient(accessToken).get<{ agent_types: AgentType[] }>('/api/v1/agent-types'),
  ]);
  if (bundles.status === 'rejected') {
    return failure('[loadBundles]', bundles.reason, 'the bundles');
  }
  const assigned =
    agents.status === 'fulfilled'
      ? (agents.value?.agent_types ?? []).flatMap((a) => a.bundles ?? [])
      : null;
  return {
    ok: true,
    data: bundles.value.bundles.map((b) => ({
      ...b,
      agentCount: assigned && assigned.filter((slug) => slug === b.slug).length,
    })),
  };
}

export async function loadBundle(accessToken: string, slug: string): Promise<Loaded<SkillBundle>> {
  try {
    return { ok: true, data: await fetchBundle(accessToken, slug) };
  } catch (err) {
    return failure('[loadBundle]', err, 'this bundle');
  }
}

/** The agents the caller can see a bundle assigned to, each with when its newest run started. */
export async function loadBundleAgents(
  accessToken: string,
  slug: string,
): Promise<Loaded<BundleAgent[]>> {
  const client = agentsClient(accessToken);
  let agents: AgentType[];
  try {
    const query = new URLSearchParams({ bundle: slug });
    agents =
      (await client.get<{ agent_types: AgentType[] }>(`/api/v1/agent-types?${query}`))
        ?.agent_types ?? [];
  } catch (err) {
    console.error('[loadBundleAgents] failed:', err);
    return loadFailure(err, 'the agents');
  }
  // The newest run is a nicety, read only for the agents the page shows before "+N more".
  const lastRuns = await Promise.allSettled(
    agents
      .slice(0, SHOWN_BUNDLE_AGENTS)
      .map((a) =>
        client.get<RunsPage>(
          `/api/v1/runs?${new URLSearchParams({ agent_type_id: a.id, limit: '1' })}`,
        ),
      ),
  );
  return {
    ok: true,
    data: agents.map((a, i) => {
      const page = lastRuns[i];
      return {
        name: a.name,
        slug: a.slug,
        state: a.state,
        lastRunAt:
          page?.status === 'fulfilled' ? (page.value?.runs[0]?.created_at ?? null) : undefined,
      };
    }),
  };
}

export async function loadMarketplaces(accessToken: string): Promise<Loaded<Marketplace[]>> {
  try {
    return { ok: true, data: (await fetchMarketplaces(accessToken)).marketplaces };
  } catch (err) {
    return failure('[loadMarketplaces]', err, 'the Marketplaces');
  }
}

/** skills-service takes at most 200 keys. */
const MAX_KEYS = 200;

const EMPTY_PAGE: SkillsPage = { skills: [], total: 0, offset: 0, limit: PAGE_SIZE };

/**
 * One page of the overview. The Favourites view asks for the user's keys; with none it is empty,
 * since no keys would otherwise mean every skill.
 */
export async function loadSkills(
  accessToken: string,
  browse: SkillsBrowse,
  favourites: string[],
): Promise<Loaded<SkillsPage>> {
  const keys = favourites.filter(Boolean).slice(0, MAX_KEYS);
  if (browse.favourites && keys.length === 0) return { ok: true, data: EMPTY_PAGE };
  try {
    const data = await fetchSkills(accessToken, {
      marketplace: browse.marketplace,
      keys: browse.favourites ? keys : [],
      search: browse.search,
      offset: (browse.page - 1) * PAGE_SIZE,
      limit: PAGE_SIZE,
    });
    return { ok: true, data };
  } catch (err) {
    return failure('[loadSkills]', err, 'the skills', !!browse.marketplace);
  }
}

export async function loadSkill(
  accessToken: string,
  marketplace: string,
  path: string,
): Promise<Loaded<Skill>> {
  try {
    return { ok: true, data: await fetchSkill(accessToken, marketplace, path) };
  } catch (err) {
    return failure('[loadSkill]', err, 'this skill');
  }
}

export async function loadSkillFile(
  accessToken: string,
  marketplace: string,
  path: string,
  file: string,
): Promise<Loaded<SkillFile>> {
  try {
    return { ok: true, data: await fetchSkillFile(accessToken, marketplace, path, file) };
  } catch (err) {
    return failure('[loadSkillFile]', err, 'this file');
  }
}

/** Copy for an unavailable Marketplace whose 502 carries no reason of its own. */
const UPSTREAM_FAILURE = 'This Marketplace could not be loaded. Try again later.';

/**
 * A 502 means the Marketplace is unavailable, with skills-service's reason for the user. On the
 * skills page a listed Marketplace's 404 means a missing repository or ref and reads the same.
 */
function failure(caller: string, err: unknown, subject: string, listed = false): Loaded<never> {
  console.error(`${caller} failed:`, err);
  const unavailable =
    err instanceof ApiError &&
    (err.code === 'marketplace_unavailable' || (listed && err.status === 404));
  if (unavailable) return { ok: false, status: 502, message: err.message || UPSTREAM_FAILURE };
  const failed = loadFailure(err, subject);
  return !failed.ok && failed.status >= 500 ? { ...failed, status: 500 } : failed;
}
