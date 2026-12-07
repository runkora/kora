import type { TenantLimitUsageRaw } from '@runkora/shared/api';

/** The levels kora-agents reports: the highest threshold that use has reached of the limit. */
export type LimitLevel = 0 | 50 | 80 | 100;

/** One limit as the page shows it. */
export interface LimitRow {
  /** The name the API uses, such as `concurrent_runs`. */
  name: string;
  label: string;
  /** What the limit counts, in a few words. */
  description: string;
  used: number;
  limit: number;
  level: LimitLevel;
  /** Use as a share of the limit, from 0 to 100. */
  percent: number;
  /** ISO 8601 time the entry was last written. */
  updatedAt: string;
}

/** The limits kora-agents reports, in the order the page lists them. */
const KNOWN_LIMITS: ReadonlyArray<{ name: string; label: string; description: string }> = [
  { name: 'agents', label: 'Agents', description: 'Agents the tenant has.' },
  { name: 'triggers', label: 'Triggers', description: 'Triggers the tenant has.' },
  { name: 'roles', label: 'Roles', description: 'Roles the tenant has.' },
  {
    name: 'concurrent_runs',
    label: 'Concurrent runs',
    description: 'Runs that are starting or running at one time.',
  },
  {
    name: 'concurrent_sandboxes',
    label: 'Concurrent sandboxes',
    description: 'Sandbox pods the tenant has at one time.',
  },
];

const LEVELS: readonly LimitLevel[] = [0, 50, 80, 100];

/** A level the page does not know reads as the highest known level at or below it. */
function toLevel(level: number): LimitLevel {
  return [...LEVELS].reverse().find((l) => level >= l) ?? 0;
}

/** Use as a share of the limit, held to 0 through 100. A limit of 0 is full once anything is used. */
export function usagePercent(used: number, limit: number): number {
  if (limit <= 0) return used > 0 ? 100 : 0;
  return Math.min(Math.max((used / limit) * 100, 0), 100);
}

/**
 * Turns the API map into rows. Known limits come first in a fixed order, then any name a newer
 * kora-agents reports, sorted, shown under its own name. A limit the tenant does not set has no
 * entry and no row.
 */
export function toLimitRows(usage: Record<string, TenantLimitUsageRaw>): LimitRow[] {
  const known = new Set(KNOWN_LIMITS.map((k) => k.name));
  const described = KNOWN_LIMITS.map((k) => ({ ...k, entry: usage[k.name] }));
  const extra = Object.keys(usage)
    .filter((name) => !known.has(name))
    .sort()
    .map((name) => ({ name, label: name, description: '', entry: usage[name] }));
  return [...described, ...extra].flatMap(({ entry, ...meta }) =>
    entry === undefined
      ? []
      : [
          {
            ...meta,
            used: entry.used,
            limit: entry.limit,
            level: toLevel(entry.level),
            percent: usagePercent(entry.used, entry.limit),
            updatedAt: entry.updatedAt,
          },
        ],
  );
}
