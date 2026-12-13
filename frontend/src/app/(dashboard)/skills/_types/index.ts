import type {
  AgentTypeState,
  BundleSkill,
  BundleSkillRef,
  Marketplace,
  SkillBundle,
  SkillSummary,
} from '@runkora/shared/api';
import type { UserPreferences } from '../../_preferences/preferences.schema';
import { APP_ROUTES } from '@runkora/lib/routing';

/** A bundle with the number of agents it is assigned to, or null when the agents could not be read. */
export interface BundleRow extends SkillBundle {
  agentCount: number | null;
}

/**
 * An agent a bundle is assigned to. `lastRunAt` is null when it has never run, and undefined when it
 * was not read: past the agents the page shows first, or when the read failed.
 */
export interface BundleAgent {
  name: string;
  slug: string;
  state: AgentTypeState;
  lastRunAt?: string | null;
}

/** The items a list of bundles or agents shows before "+N more". */
export const SHOWN_FIRST = 8;

/** Creating, changing and deleting bundles needs this scope; reading them needs only skills:read. */
export const BUNDLES_WRITE_SCOPE = 'skills:bundles:write';

export type SkillsTab = 'catalog' | 'bundles';

/** The Skills page tab a URL names: `?tab=bundles`, or the Catalog. */
export const toTab = (tab: unknown): SkillsTab => (tab === 'bundles' ? 'bundles' : 'catalog');

/** A bundle declared in git changes only in git. */
export const isDeclared = (bundle: { source: string }) => bundle.source === 'crd';

/** The longest slug skills-service takes: a DNS label. */
export const MAX_BUNDLE_SLUG = 63;

const SLUG_PATTERN = /^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$/;

/** Typed slug text as far as it can be a slug: lowercase letters, digits and hyphens. */
export function slugText(text: string): string {
  return text
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, '-')
    .slice(0, MAX_BUNDLE_SLUG);
}

/** The slug a name suggests, with no hyphen at either end. */
export function slugFromName(name: string): string {
  return slugText(name.replace(/[^A-Za-z0-9]+/g, '-'))
    .replace(/-+/g, '-')
    .replace(/^-|-$/g, '');
}

export const isBundleSlug = (slug: string) => SLUG_PATTERN.test(slug);

/** The refs of a bundle's skills, as a write sends them. */
export const bundleRefs = (skills: BundleSkillRef[]): BundleSkillRef[] =>
  skills.map(({ marketplace, path }) => ({ marketplace, path }));

/** A bundle skill's title, or its folder name while its Marketplace cannot be read. */
export const bundleSkillTitle = (s: BundleSkill) => s.skill?.title ?? s.path.split('/').pop()!;

/** A catalog skill as a bundle skill, at the commit its Marketplace serves. */
export function toBundleSkill(skill: SkillSummary, marketplaces: Marketplace[]): BundleSkill {
  const m = marketplaces.find((x) => x.slug === skill.marketplace);
  return {
    marketplace: skill.marketplace,
    path: skill.path,
    skill,
    repository: m?.repository ?? skill.marketplace,
    ref: m?.ref ?? '',
    commit: m?.commit ?? '',
  };
}

/** The shortest search skills-service applies; the page uses the same rule. */
export const MIN_SEARCH_LENGTH = 3;

/** Both views show ten skills a page, an even number that keeps the two-column grid full. */
export const PAGE_SIZE = 10;

/**
 * The browse state the overview URL holds. `marketplace` is a slug, or empty for every
 * Marketplace; `favourites` shows the user's favourites instead.
 */
export interface SkillsBrowse {
  marketplace: string;
  favourites: boolean;
  search: string;
  page: number;
}

/** What the overview shows: the Marketplaces for the chips and one page of skills. */
export interface SkillsOverview {
  marketplaces: Marketplace[];
  browse: SkillsBrowse;
  skills: SkillSummary[];
  total: number;
  /** Marketplaces an all-Marketplaces page left out because they could not be read. */
  failures: { marketplace: string; message: string }[];
}

/** A failed load. A 502 means the Marketplace is unavailable, and the message says why. */
export interface SkillsLoadError {
  status: number;
  message: string;
}

/** The `marketplace:path` key a favourite is stored under. */
export function skillKey(skill: { marketplace: string; path: string }): string {
  return `${skill.marketplace}:${skill.path}`;
}

/** The preferences with one skill added to or removed from the favourites. */
export function toggleFavouriteKey(prev: UserPreferences, key: string): UserPreferences {
  const keys = prev.skills.favouriteSkills;
  const next = keys.includes(key) ? keys.filter((k) => k !== key) : [...keys, key];
  return { ...prev, skills: { favouriteSkills: next } };
}

/** The browse values as a query string, for the overview URL and a skill's way back to it. */
export function browseQuery(browse: SkillsBrowse, tab: SkillsTab = 'catalog'): string {
  const query = new URLSearchParams();
  if (tab === 'bundles') query.set('tab', tab);
  if (browse.favourites) query.set('favourites', '1');
  else if (browse.marketplace) query.set('marketplace', browse.marketplace);
  if (browse.search) query.set('search', browse.search);
  if (browse.page > 1) query.set('page', String(browse.page));
  const qs = query.toString();
  return qs ? `?${qs}` : '';
}

/** A skill's page, carrying the browse values so its Skills link returns to the same results. */
export function skillHref(skill: { marketplace: string; path: string }, browse: SkillsBrowse) {
  return `${APP_ROUTES.skills.skill(skill.marketplace, skill.path)}${browseQuery(browse)}`;
}

/** Next hands dynamic params over still percent-encoded. A malformed escape reads as not found. */
export function decodeParam(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return '';
  }
}

/** The length of a search in code points, as skills-service counts runes. */
export function searchLength(text: string): number {
  return [...text.trim()].length;
}

/** Search text as the API applies it: trimmed, and empty below MIN_SEARCH_LENGTH. */
export function toSearch(text: unknown): string {
  const trimmed = typeof text === 'string' ? text.trim() : '';
  return searchLength(trimmed) < MIN_SEARCH_LENGTH ? '' : trimmed;
}

/** Reads browse values from a URL or request query. A missing or invalid page is page 1. */
export function toBrowse(query: {
  marketplace?: unknown;
  favourites?: unknown;
  search?: unknown;
  page?: unknown;
}): SkillsBrowse {
  const page = Number(query.page);
  // skills-service rejects an offset past its integer range; no tenant has this many pages.
  const lastPage = 100_000;
  const favourites = query.favourites === '1';
  return {
    marketplace: !favourites && typeof query.marketplace === 'string' ? query.marketplace : '',
    favourites,
    search: toSearch(query.search),
    page: Number.isInteger(page) && page > 1 ? Math.min(page, lastPage) : 1,
  };
}
