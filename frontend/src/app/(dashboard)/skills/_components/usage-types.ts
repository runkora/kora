/** @tier 3 — Skill and bundle usage views share aggregates and page history independently. */
import type { SkillUsageResponse } from '@runkora/shared/api';
import type { Period } from '../../agents/_lib/spend';

export const pageSize = 8;
export const previewRows = 4;

export type RunFilters = Record<'agents' | 'skills' | 'invocations', string[]>;
export type HistoryQuery = RunFilters & {
  page: number;
  query: string;
  sort: 'at' | 'calls';
  dir: 'asc' | 'desc';
};
export const initialHistory: HistoryQuery = {
  agents: [],
  skills: [],
  invocations: [],
  page: 0,
  query: '',
  sort: 'at',
  dir: 'desc',
};

export const invocationOptions = [
  'No invocations',
  'One invocation',
  'Multiple invocations',
  'Repeated skill',
];

type UsageRun = SkillUsageResponse['runs'][number];
export type UsageWindow = SkillUsageResponse;

export type SkillHistoryQuery = {
  page: number;
  query: string;
  outcome: string;
  agent: string;
  bundle: string;
};

export type SkillUsageRun = UsageRun & { name: string; marketplace: string };
export type SkillUsageWindow = Pick<
  SkillUsageResponse,
  'total' | 'agents' | 'bundles' | 'matches'
> & {
  runs: SkillUsageRun[];
};

// Keep the loader stable for each subject. A new loader clears the previous report.
export type UsageLoader<Query, Data> = (
  period: Period,
  filters: Query,
  signal: AbortSignal,
) => Promise<Data | number>;
export type RunHref = (run: UsageRun) => string;
