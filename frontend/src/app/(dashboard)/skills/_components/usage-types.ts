/** @tier 3 — Skill and bundle usage views share aggregates and page history independently. */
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

export type UsageTotals = {
  attached: number;
  used: number;
  calls: number;
  unknown?: number;
  latest?: string;
};

export type UsageGroup = UsageTotals & { key: string; name: string };

export type UsageRun = {
  id: string;
  agent: string;
  agentSlug: string;
  at: number;
  calls: number;
  skills: { key: string; name: string; count: number }[];
};

export type UsageWindow = {
  total: UsageTotals;
  single: number;
  repeats: number;
  buckets: { at: number; attached: number; used: number }[];
  skills: UsageGroup[];
  agents: UsageGroup[];
  runs: UsageRun[];
  matches: number;
};

export type SkillHistoryQuery = {
  page: number;
  query: string;
  outcome: string;
  agent: string;
  bundle: string;
};

export type SkillUsageRun = {
  id: string;
  title: string;
  agent: string;
  bundles: string[];
  name: string;
  marketplace: string;
  commit?: string;
  calls: number;
  untracked: boolean;
};

export type SkillUsageWindow = {
  total: UsageTotals;
  agents: UsageGroup[];
  bundles: UsageGroup[];
  runs: SkillUsageRun[];
  matches: number;
};

// Keep the loader stable for each subject. A new loader clears the previous report.
export type UsageLoader<Query, Data> = (
  period: Period,
  filters: Query,
  signal: AbortSignal,
) => Promise<Data | number>;
export type RunHref = (run: UsageRun) => string;
