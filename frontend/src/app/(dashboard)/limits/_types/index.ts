import type { TenantConfiguredLimitsRaw, TenantLimitUsageRaw } from '@runkora/shared/api';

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
    description: 'Runs that hold a pod: starting, running, idle or completing.',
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
  return LEVELS.findLast((l) => level >= l) ?? 0;
}

/** Use as a share of the limit, held to 0 through 100. A limit of 0 refuses every create, so it reads full. */
export function usagePercent(used: number, limit: number): number {
  if (limit <= 0) return 100;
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

/** A limit that has a configured value and no usage, as the page shows it. */
export interface ConfiguredRow {
  name: string;
  label: string;
  description: string;
  /** The configured value in words, such as `600 requests per minute`. */
  value: string;
}

/**
 * Turns the configured limits into rows: the request rate, then the sandbox size cap. kora keeps no
 * total of either, so a row has a value and no use. A limit the tenant does not set has no row.
 */
export function toConfiguredRows(configured: TenantConfiguredLimitsRaw): ConfiguredRow[] {
  const rows: ConfiguredRow[] = [];
  if (configured.requestsPerMinute !== undefined) {
    rows.push({
      name: 'requests_per_minute',
      label: 'Request rate',
      description: 'Inference requests the tenant may send in one minute.',
      value: `${configured.requestsPerMinute} ${configured.requestsPerMinute === 1 ? 'request' : 'requests'} per minute`,
    });
  }
  const size = configured.sandboxSize;
  const dimensions = size
    ? (
        [
          ['CPU', size.cpu],
          ['Memory', size.memory],
          ['Disk', size.disk],
        ] as const
      ).flatMap(([label, value]) => (value ? [`${label} ${value}`] : []))
    : [];
  if (dimensions.length > 0) {
    rows.push({
      name: 'sandbox_size',
      label: 'Sandbox size',
      description:
        'The most one sandbox may use. A dimension not listed has no cap below the install maximum.',
      value: dimensions.join(', '),
    });
  }
  return rows;
}
