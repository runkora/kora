// ── Display-layer types for the Agents feature ────────────────────────────────
//
// AgentTypeRow and RunRow are the shapes consumed by all UI components.
// Raw API shapes (AgentType, Run) only appear at the service layer boundary.

import { isDeclared } from '@runkora/lib/declarative';
import { FRAMEWORK_LABELS } from '@runkora/shared/agent-frameworks';
import type {
  RunSource,
  AgentEnvironment,
  AgentType,
  AgentBudget,
  AgentTypeGuardrails,
  AgentIdentityMode,
  RunWithAttribution,
  AgentTypeState,
  RunState,
  Connectivity,
  Connector,
  TriggerKind,
} from '@runkora/shared/api';

export type {
  AgentEnvironment,
  AgentIdentityMode,
  AgentTypeState,
  RunState,
  Connectivity,
  Connector,
};

/** An agent's state as a status badge: its colour, and a label where the colour alone is not enough. */
export const AGENT_STATE_STATUS: Record<AgentTypeState, 'healthy' | 'degraded' | 'error'> = {
  active: 'healthy',
  provisioning: 'degraded',
  deleting: 'error',
};
export const AGENT_STATE_LABEL: Partial<Record<AgentTypeState, string>> = {
  provisioning: 'Provisioning',
  deleting: 'Deleting',
};

/** The states of a run in flight. An idle run waits for a message and is not live. */
export const LIVE_RUN_STATES: readonly RunState[] = ['pending', 'starting', 'active', 'completing'];

/** Runs per page on the agent's Runs tab. */
export const RUNS_PAGE_SIZE = 50;

export interface AgentTypeRow {
  id: string;
  name: string;
  slug: string;
  description: string;
  /** Human-readable label, e.g. "Claude Code" for framework "claude-code". */
  framework: string;
  /** Raw framework value for badge variant selection. */
  frameworkKey: string;
  /** Identity model: acts as itself (autonomous) or as the person who runs it (delegated). Immutable. */
  identityMode: AgentIdentityMode;
  state: AgentTypeState;
  grantScopes: string[];
  /** Outbound egress posture (none / whitelist / open) + whitelist hosts. */
  connectivity: Connectivity;
  /** Attached credential connections + the actions granted through each. */
  connectors: Connector[];
  /** Governed MCP tools the agent may call (mcp:<server>:<tool>:use). */
  mcpTools: string[];
  maxConcurrentRuns: number;
  /** Loop-guard thresholds as stored; absent fields take the platform defaults. */
  guardrails: AgentTypeGuardrails;
  systemPrompt: string;
  createdAt: string;
  updatedAt: string;
  /** Model identifier, e.g. "anthropic/claude-sonnet-4-6". */
  modelId: string;
  /** Budget on the agent's policy grant (present on detail reads when configured). */
  budget: AgentBudget | null;
  /** Attached environments. One is the default. Empty means the kora base image. */
  environments: AgentEnvironment[];
  /** Slugs of the assigned skill bundles. */
  bundles: string[];
  /** Whether the caller may start a run of this agent. */
  canRun: boolean;
  /** Whether the caller may change this agent. */
  canEdit: boolean;
  /** Whether the caller may delete this agent. */
  canDelete: boolean;
  /** Declared in the configuration repository: read-only here. */
  declared: boolean;
  /** The repository that drives a declared item, if its resource names one. */
  repository?: string;
}

export interface RunRow {
  id: string;
  agentTypeId: string;
  agentTypeName: string;
  agentTypeSlug: string;
  state: RunState;
  createdBy: string;
  /** Display name of the person who started the run (BFF-resolved), or null when unresolvable. */
  createdByName: string | null;
  /** The trigger that started this run, when one did. */
  startedByTrigger: {
    triggerId: string;
    triggerName: string | null;
    /** The trigger's kind, null on runs recorded before the kind was. */
    triggerKind: TriggerKind | null;
    deliveryId: string | null;
    /**
     * Who caused the delivery: the matched person's name, or the outside account's name when
     * `matched` is false. A null name is an account that reports none, known by its provider.
     */
    sender: {
      name: string | null;
      matched: boolean;
      provider: RunSource['provider'] | null;
      /** The outside account's own name, which the search also reads for a matched person. */
      accountName?: string;
    } | null;
  } | null;
  /** Links to what started the run; empty when none recorded. */
  sources: RunSource[];
  /** True when the owning agent is delegated — the run acted on the starter's behalf and is private to them. */
  delegated: boolean;
  startedAt: string | null;
  completedAt: string | null;
  createdAt: string;
  /** Elapsed ms: completedAt - startedAt, or now - startedAt for active runs, or null if not started. */
  durationMs: number | null;
  /** Number of tool calls made during this run, or null if not available. */
  toolCalls: number | null;
  /** Estimated inference cost in USD, or null when the API did not return usage. */
  costUsd?: number | null;
  /** LLM-generated one-sentence summary of the run's task intent, or null if not available. */
  summary: string | null;
}

// ── Transformers ──────────────────────────────────────────────────────────────

export function toAgentTypeRow(a: AgentType): AgentTypeRow {
  return {
    id: a.id,
    name: a.name,
    slug: a.slug,
    description: a.description,
    framework: FRAMEWORK_LABELS[a.framework] ?? a.framework,
    frameworkKey: a.framework,
    identityMode: a.identity_mode ?? 'autonomous',
    state: a.state,
    grantScopes: a.grant_scopes,
    connectivity: a.connectivity ?? { mode: 'none' },
    connectors: a.connectors ?? [],
    mcpTools: a.mcp_tools ?? [],
    maxConcurrentRuns: a.max_concurrent_runs,
    guardrails: a.guardrails ?? {},
    systemPrompt: a.system_prompt,
    createdAt: a.created_at,
    updatedAt: a.updated_at,
    modelId: a.model_id ?? '',
    budget: a.budget ?? null,
    environments: a.environments ?? [],
    bundles: a.bundles ?? [],
    canRun: a.can_run ?? false,
    canEdit: a.can_edit ?? false,
    canDelete: a.can_delete ?? false,
    declared: isDeclared(a),
    repository: a.repository,
  };
}

/** The fields the agents list draws, searches and sorts by. Detail and builder pages read the full row. */
export type AgentListRow = Pick<
  AgentTypeRow,
  | 'id'
  | 'name'
  | 'slug'
  | 'description'
  | 'framework'
  | 'frameworkKey'
  | 'identityMode'
  | 'state'
  | 'createdAt'
  | 'canRun'
  | 'declared'
  | 'repository'
>;

/** Keeps only the list fields, so the server sends no prompts, tools or grants to the list page. */
export function toAgentListRow(a: AgentTypeRow): AgentListRow {
  return {
    id: a.id,
    name: a.name,
    slug: a.slug,
    description: a.description,
    framework: a.framework,
    frameworkKey: a.frameworkKey,
    identityMode: a.identityMode,
    state: a.state,
    createdAt: a.createdAt,
    canRun: a.canRun,
    declared: a.declared,
    repository: a.repository,
  };
}

// indexAgentTypes builds an id→row lookup so toRunRow is O(1) per run instead of
// scanning the full agent-type list (O(runs × types)) on every render/refresh.
export function indexAgentTypes(agentTypes: AgentTypeRow[]): Map<string, AgentTypeRow> {
  return new Map(agentTypes.map((a) => [a.id, a]));
}

export function toRunRow(r: RunWithAttribution, agentTypeById: Map<string, AgentTypeRow>): RunRow {
  const agent = agentTypeById.get(r.agent_type_id);
  const startedMs = r.started_at ? new Date(r.started_at).getTime() : null;
  const endMs = r.completed_at ? new Date(r.completed_at).getTime() : null;
  const durationMs = startedMs !== null ? (endMs ?? Date.now()) - startedMs : null;
  const sender = r.started_by?.sender;
  return {
    id: r.id,
    agentTypeId: r.agent_type_id,
    agentTypeName: agent?.name ?? r.agent_name ?? 'Unknown',
    agentTypeSlug: agent?.slug ?? r.agent_slug ?? r.agent_type_id,
    state: r.state,
    createdBy: r.created_by,
    createdByName: r.created_by_name ?? null,
    startedByTrigger: r.started_by
      ? {
          triggerId: r.started_by.trigger_id,
          triggerName: r.started_by.trigger_name ?? null,
          triggerKind: r.started_by.trigger_kind ?? null,
          deliveryId: r.started_by.delivery_id ?? null,
          sender: sender
            ? {
                // The outside id is not a name and is not shown.
                name: sender.user_name ?? sender.name ?? null,
                // A matched person with no display name has nothing to show but the outside account.
                matched: Boolean(sender.user_name),
                accountName: sender.name,
                provider: r.sources?.find((s) => s.kind === 'trigger')?.provider ?? null,
              }
            : null,
        }
      : null,
    sources: r.sources ?? [],
    delegated: (agent?.identityMode ?? r.identity_mode) === 'delegated',
    startedAt: r.started_at,
    completedAt: r.completed_at,
    createdAt: r.created_at,
    durationMs,
    toolCalls: r.tool_calls ?? null,
    costUsd: r.usage?.cost_usd ?? null,
    summary: r.summary ?? null,
  };
}

/**
 * Whether a run row matches the agent Runs tab's search: its id, title, starter, trigger, the
 * person or outside account its trigger's sender names, or a source link.
 */
export function runRowMatches(row: RunRow, q: string): boolean {
  const trigger = row.startedByTrigger;
  return [
    row.id,
    row.summary,
    row.createdByName,
    row.createdBy,
    trigger?.triggerName,
    trigger?.sender?.name,
    trigger?.sender?.accountName,
    ...row.sources.map((s) => s.label),
  ].some((text) => text?.toLowerCase().includes(q) ?? false);
}

// ── Utilities ─────────────────────────────────────────────────────────────────

export function formatDuration(ms: number | null): string {
  if (ms === null) return '—';
  const s = Math.floor(ms / 1000);
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m ${s % 60}s`;
  return `${Math.floor(m / 60)}h ${m % 60}m`;
}

/** "4m", "3h", "2d" for a span of seconds, or `under` below a minute. */
function shortSpan(seconds: number, under: string): string {
  if (seconds < 60) return under;
  const m = Math.floor(seconds / 60);
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h}h`;
  return `${Math.floor(h / 24)}d`;
}

/** "now", "4m", "3h", "2d": how long ago, short enough for a row's right edge. */
export function shortRelativeTime(iso: string, now = Date.now()): string {
  return shortSpan(Math.max(0, Math.floor((now - new Date(iso).getTime()) / 1000)), 'now');
}

/** "45s", "4m", "3h": how long a run has taken, as short as shortRelativeTime. */
export function shortElapsed(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  return shortSpan(s, `${s}s`);
}

/**
 * A run row's title: the task summary without its full stop, "Waiting to start" before the run
 * starts, or "No task summary" after. Only the last is not `known`, and rows show it muted.
 */
export function runTitle(r: Pick<RunRow, 'summary' | 'state'>): { text: string; known: boolean } {
  if (r.summary) return { text: r.summary.replace(/\.$/, ''), known: true };
  if (r.state === 'pending' || r.state === 'starting')
    return { text: 'Waiting to start', known: true };
  return { text: 'No task summary', known: false };
}

/**
 * Returns a human-readable relative time string for a given ISO timestamp.
 * Examples: "just now", "2 minutes ago", "3 hours ago", "4 days ago".
 */
export function formatRelativeTime(iso: string): string {
  const diffMs = Date.now() - new Date(iso).getTime();
  const diffS = Math.floor(diffMs / 1000);
  if (diffS < 60) return 'just now';
  const diffM = Math.floor(diffS / 60);
  if (diffM < 60) return `${diffM} minute${diffM !== 1 ? 's' : ''} ago`;
  const diffH = Math.floor(diffM / 60);
  if (diffH < 24) return `${diffH} hour${diffH !== 1 ? 's' : ''} ago`;
  const diffD = Math.floor(diffH / 24);
  return `${diffD} day${diffD !== 1 ? 's' : ''} ago`;
}

/** The install's default run cap for a new agent; it matches the kora-agents config. */
export const DEFAULT_MAX_CONCURRENT_RUNS = 20;

// ── Loop guardrails ───────────────────────────────────────────────────────────

/** Platform defaults for the loop-guard thresholds; they match the agents API. */
export const LOOP_GUARDRAIL_DEFAULTS = {
  repeatedCallWarn: 4,
  repeatedCallPause: 8,
  waitRearmWarn: 6,
  waitRearmPause: 12,
} as const;

/**
 * The loop thresholds as form values. Each pair has a switch: off sends no
 * override, so the agent type takes the platform defaults.
 */
export interface LoopGuardrailValues {
  repeatedCallOn: boolean;
  repeatedCallWarn: string;
  repeatedCallPause: string;
  waitRearmOn: boolean;
  waitRearmWarn: string;
  waitRearmPause: string;
}

/** Form values for stored thresholds: a pair is on when either of its fields is set. */
export function loopGuardrailValues(g: AgentTypeGuardrails | undefined): LoopGuardrailValues {
  const d = LOOP_GUARDRAIL_DEFAULTS;
  return {
    repeatedCallOn: g?.repeated_call_warn != null || g?.repeated_call_pause != null,
    repeatedCallWarn: String(g?.repeated_call_warn ?? d.repeatedCallWarn),
    repeatedCallPause: String(g?.repeated_call_pause ?? d.repeatedCallPause),
    waitRearmOn: g?.wait_rearm_warn != null || g?.wait_rearm_pause != null,
    waitRearmWarn: String(g?.wait_rearm_warn ?? d.waitRearmWarn),
    waitRearmPause: String(g?.wait_rearm_pause ?? d.waitRearmPause),
  };
}

/** The same rules the API applies to a pair that is on: warn is a whole number of at least 1, pause is greater than warn. */
export function loopGuardrailErrors(
  v: LoopGuardrailValues,
): Partial<Record<'repeatedCall' | 'waitRearm', string>> {
  const errors: Partial<Record<'repeatedCall' | 'waitRearm', string>> = {};
  const check = (warnText: string, pauseText: string): string | undefined => {
    const warn = Number(warnText);
    const pause = Number(pauseText);
    if (!Number.isInteger(warn) || warn < 1)
      return 'Warn after must be a whole number of at least 1.';
    if (!Number.isInteger(pause) || pause <= warn)
      return 'Pause after must be greater than warn after.';
    return undefined;
  };
  const repeated = v.repeatedCallOn && check(v.repeatedCallWarn, v.repeatedCallPause);
  if (repeated) errors.repeatedCall = repeated;
  const waits = v.waitRearmOn && check(v.waitRearmWarn, v.waitRearmPause);
  if (waits) errors.waitRearm = waits;
  return errors;
}

/** The API payload: the pairs that are switched on. */
export function loopGuardrailsPayload(v: LoopGuardrailValues): AgentTypeGuardrails {
  const out: AgentTypeGuardrails = {};
  if (v.repeatedCallOn) {
    out.repeated_call_warn = Number(v.repeatedCallWarn);
    out.repeated_call_pause = Number(v.repeatedCallPause);
  }
  if (v.waitRearmOn) {
    out.wait_rearm_warn = Number(v.waitRearmWarn);
    out.wait_rearm_pause = Number(v.waitRearmPause);
  }
  return out;
}

// ── Attached environments ─────────────────────────────────────────────────────
// The API requires exactly one attached environment to be the default.
// These helpers keep the draft list in that shape as the user edits it.

/** Attaches or detaches an environment. The first attached becomes the default. */
export function toggleEnvironment(list: AgentEnvironment[], id: string): AgentEnvironment[] {
  if (!list.some((e) => e.environment_id === id)) {
    return [...list, { environment_id: id, is_default: list.length === 0 }];
  }
  const rest = list.filter((e) => e.environment_id !== id);
  if (rest.length > 0 && !rest.some((e) => e.is_default)) {
    return rest.map((e, i) => ({ ...e, is_default: i === 0 }));
  }
  return rest;
}

/** Marks one attached environment as the default. */
export function setDefaultEnvironment(list: AgentEnvironment[], id: string): AgentEnvironment[] {
  return list.map((e) => ({ ...e, is_default: e.environment_id === id }));
}
