/**
 * Builds the run page's view from what the run hook holds: the run record, its agent and the
 * transcript the event stream replayed. Tool calls arrive with each harness's own tool name and
 * input, and are read into ACP's shape here so every harness renders the same way.
 */
import type { IconName } from '@runkora/hades';
import { PROVIDER_ICON, PROVIDER_NAME } from '@runkora/components';
import type {
  RunBudgetStop,
  RunEventSummary,
  RunSender,
  RunSkills,
  RunSource,
  RunWithAttribution,
} from '@runkora/shared/api';
import { fmtDateTime } from '@runkora/utils';
import { relativeTime } from '@runkora/lib/relative-time';
import { isSafeUrl } from '@runkora/lib/safe-url';
import type { HumanTurn, RunChatState, ToolCall } from '../_types';
import type { UseRunReturn } from '../_hooks/use-run';
import { describeTool, policyDenial, type ToolKind } from './tool-activity';
import {
  commandParts,
  ENDED,
  stepOf,
  str,
  type RunSkillView,
  type AcpKind,
  type AcpToolCall,
  type Entry,
  type Plan,
  type QueuedMessage,
  type RunBundleView,
  type RunView,
  type TriggerEventSummary,
  type TriggerOrigin,
} from './run-view';

const ACP_KIND: Record<ToolKind, AcpKind> = {
  command: 'execute',
  read: 'read',
  write: 'edit',
  search: 'search',
  web: 'fetch',
  agent: 'other',
  mcp: 'other',
  platform: 'other',
  other: 'other',
};

/** The text of each file an edit call changed, from Claude Code's and OpenCode's inputs. */
function diffsOf(name: string, input: Record<string, unknown>): AcpToolCall['diffs'] {
  const path = str(input.file_path) ?? str(input.filePath) ?? str(input.notebook_path);
  if (!path) return undefined;
  if (name === 'Write' || name === 'write')
    return [{ path, oldText: null, newText: String(input.content ?? '') }];
  if (Array.isArray(input.edits))
    return input.edits.map((e: { old_string?: unknown; new_string?: unknown }) => ({
      path,
      oldText: String(e.old_string ?? ''),
      newText: String(e.new_string ?? ''),
    }));
  const oldText = input.old_string ?? input.oldString;
  const newText = input.new_string ?? input.newString;
  return typeof oldText === 'string' && typeof newText === 'string'
    ? [{ path, oldText, newText }]
    : undefined;
}

/** A Codex fileChange's paths and kinds; its text is not recorded. */
function changesOf(input: Record<string, unknown>): AcpToolCall['changes'] {
  if (!Array.isArray(input.changes)) return undefined;
  return input.changes.flatMap((c: { path?: unknown; kind?: unknown }) => {
    const path = str(c?.path);
    const kind = str(c?.kind) ?? str((c?.kind as { type?: unknown } | undefined)?.type);
    if (!path) return [];
    return [{ path, kind: kind === 'add' || kind === 'delete' ? kind : 'update' }];
  });
}

/** A call recorded under the harness's own tool name, read into ACP's shape. */
export function acpCallOf(tool: ToolCall): AcpToolCall {
  const d = describeTool(tool.name, tool.input);
  const kind: AcpKind = d.kind === 'web' && !str(tool.input.url) ? 'search' : ACP_KIND[d.kind];
  const exit = d.kind === 'command' ? /Exit code (\d+)/.exec(tool.result) : null;
  const denial = policyDenial(tool);
  // OpenCode names the platform's runtime tools runtime_<tool>.
  const toolName = tool.name.replace(/^runtime_/, 'mcp__runtime__');
  return {
    id: tool.id,
    kind,
    title: d.target ? `${d.label} ${d.target}` : d.label,
    status:
      tool.status === 'running' ? 'in_progress' : tool.status === 'error' ? 'failed' : 'completed',
    rawInput: tool.input,
    ...(tool.result ? { output: tool.result } : {}),
    ...(exit ? { exitCode: Number(exit[1]) } : {}),
    ...(d.kind === 'write' ? { diffs: diffsOf(tool.name, tool.input) } : {}),
    ...(tool.name === 'fileChange' ? { changes: changesOf(tool.input) } : {}),
    meta: { toolName, ...(tool.parentId ? { parentId: tool.parentId } : {}) },
    startedAt: tool.startedAt ?? tool.receivedAt,
    endedAt: tool.endedAt,
    ...(tool.truncated ? { truncated: { originalBytes: tool.originalBytes } } : {}),
    ...(denial
      ? {
          policy: {
            allowed: false,
            scope: '',
            reason: denial.blocked ? `Blocked ${denial.blocked}` : 'Blocked by policy',
          },
        }
      : {}),
  };
}

const PLAN_TOOLS = new Set(['TodoWrite', 'todowrite']);
const PLAN_STATUS: Record<string, Plan['items'][number]['status']> = {
  completed: 'done',
  in_progress: 'active',
};

/** The agent's to-do list, from a TodoWrite call. */
function planOf(tool: ToolCall): Plan {
  const todos = Array.isArray(tool.input.todos) ? tool.input.todos : [];
  return {
    items: todos.map((t: { content?: unknown; status?: unknown }) => ({
      text: String(t?.content ?? ''),
      status: PLAN_STATUS[String(t?.status)] ?? 'pending',
    })),
  };
}

const VIA_ICON: Record<string, IconName> = {
  manual: 'play',
  scheduled: 'clock',
  event: 'activity',
  webhook: 'webhook',
};

/** A recorded event summary, drawn with the icon of the system it came from. */
export function eventSummaryOf(e: RunEventSummary, origin: TriggerOrigin): TriggerEventSummary {
  const icon =
    (origin.provider && PROVIDER_ICON[origin.provider]) ||
    (origin.via && VIA_ICON[origin.via]) ||
    'zap';
  const p = e.preview;
  // A preview that only repeats the object's name, with nothing else to say, is not drawn.
  const informative =
    p &&
    (p.facts?.length ||
      p.status ||
      p.added !== undefined ||
      p.removed !== undefined ||
      p.title !== e.object.label);
  return {
    actor: { ...e.actor, ...(e.actor.kind === 'person' ? {} : { icon }) },
    verb: e.verb,
    object: e.object,
    ...(e.quote ? { quote: e.quote } : {}),
    ...(p && informative
      ? {
          unfurl: {
            icon,
            title: p.title,
            meta: p.facts ?? [],
            ...(p.added !== undefined || p.removed !== undefined
              ? { diff: { added: p.added ?? 0, removed: p.removed ?? 0 } }
              : {}),
            ...(p.status ? { status: p.status } : {}),
          },
        }
      : {}),
  };
}

/**
 * An event by the run's matched sender names the person first: "Dev (justinwilkin)". An event
 * with no outside id is the sender's only when it started the run.
 */
function withMatchedPerson(
  event: TriggerEventSummary,
  sender: RunSender | undefined,
  starting: boolean,
): TriggerEventSummary {
  const actor = event.actor;
  if (!sender?.user_name || sender.match === 'none' || actor.kind !== 'person') return event;
  const same = actor.external_id ? actor.external_id === sender.external_id : starting;
  if (!same) return event;
  const name = sender.name ? `${sender.user_name} (${sender.name})` : sender.user_name;
  return { ...event, actor: { ...actor, name } };
}

/** The provider of the delivery that started the run, from its trigger link. */
function triggerProvider(sources: RunSource[]): RunSource['provider'] {
  return sources.find((s) => s.kind === 'trigger')?.provider;
}

/** The provider a sender records, when it is one the console names. Older records have none. */
function senderProvider(sender: RunSender | undefined): RunSource['provider'] {
  const provider = sender?.provider;
  return provider && Object.hasOwn(PROVIDER_NAME, provider)
    ? (provider as keyof typeof PROVIDER_NAME)
    : undefined;
}

/**
 * A message to the run. A trigger_message is a trigger joining the run; the first message of a
 * trigger-started run is the trigger's own; any other is a person's, named by its sender.
 */
function messageEntry(
  t: HumanTurn,
  first: boolean,
  run: RunWithAttribution | null,
): Extract<Entry, { type: 'message' }> {
  const time = t.timestamp.slice(0, 5);
  const started = run?.started_by;
  if (t.fromTrigger || (first && started && !t.sender)) {
    // The run records the sender of the delivery that started it; a joined message carries its own.
    const s = t.fromTrigger ? t.triggerSender : started?.sender;
    // A message's own sender names its provider: a Slack message can join a run GitHub started.
    const provider = senderProvider(s) ?? triggerProvider(run?.sources ?? []);
    const origin: TriggerOrigin = {
      via: t.fromTrigger ? undefined : started?.trigger_kind,
      provider,
    };
    const name = t.fromTrigger ?? started?.trigger_name ?? 'Trigger';
    const named = s?.user_name ?? s?.name;
    // The outside id is not a name. A Slack event names its person by that id, so the event is no source either.
    const sender = s && {
      name: named ?? (provider ? `${PROVIDER_NAME[provider]} account` : 'Outside account'),
      ...(named ? {} : { unnamed: true as const }),
      match: s.match,
      key: s.match !== 'none' && s.user_id ? `id:${s.user_id}` : `ext:${s.external_id}`,
      externalId: s.external_id,
    };
    return {
      type: 'message',
      id: t.id,
      time,
      author: { kind: 'trigger', name, ...origin, ...(sender ? { sender } : {}) },
      text: t.content,
      ...(t.fromTrigger ? { joined: true } : {}),
      ...(t.event
        ? {
            // A joined message from before its sender was recorded may still be the starter's account.
            event: withMatchedPerson(
              eventSummaryOf(t.event, origin),
              s ?? started?.sender,
              !t.fromTrigger,
            ),
          }
        : {}),
    };
  }
  const name = t.sender?.name || (first && run?.created_by_name) || '';
  const principal = t.sender?.id ?? (first ? run?.created_by : undefined);
  return {
    type: 'message',
    id: t.id,
    time,
    author: name
      ? {
          kind: t.sender?.type === 'AGENT' ? 'agent' : 'person',
          name,
          ...(principal ? { id: principal } : {}),
        }
      : { kind: 'person', name: '', unrecorded: true },
    text: t.content,
    ...(t.delivery === 'failed' ? { error: t.error ?? 'The message was not sent.' } : {}),
  };
}

/** The thread in order, and the messages still waiting for the agent's next step. */
export function entriesOf(
  turns: RunChatState['turns'],
  run: RunWithAttribution | null,
  streaming: boolean,
): { entries: Entry[]; queued: QueuedMessage[] } {
  const entries: Entry[] = [];
  const queued: QueuedMessage[] = [];
  const firstHuman = turns.find((t) => t.type === 'human');
  turns.forEach((t, ti) => {
    if (t.type === 'human') {
      if (t.delivery === 'queued') queued.push({ id: t.id, text: t.content });
      else entries.push(messageEntry(t, t === firstHuman, run));
      return;
    }
    if (t.type === 'error') {
      entries.push({
        type: 'notice',
        id: t.id,
        text: t.message,
        tone: 'error',
        ...(t.detail ? { detail: t.detail } : {}),
      });
      return;
    }
    if (t.thinking?.content) {
      entries.push({
        type: 'call',
        id: `${t.id}-think`,
        call: {
          id: `${t.id}-think`,
          kind: 'think',
          title: 'Thought',
          status: 'completed',
          output: t.thinking.content,
        },
      });
    }
    const live = streaming && ti === turns.length - 1;
    t.elements.forEach((el, i) => {
      const id = `${t.id}-${i}`;
      switch (el.kind) {
        case 'text':
          entries.push({
            type: 'text',
            id,
            text: el.content,
            ...(live && i === t.elements.length - 1 ? { streaming: true } : {}),
          });
          break;
        case 'tool':
          entries.push(
            PLAN_TOOLS.has(el.tool.name)
              ? { type: 'plan', id, plan: planOf(el.tool) }
              : { type: 'call', id: el.tool.id, call: acpCallOf(el.tool) },
          );
          break;
        case 'stopped':
          entries.push({
            type: 'notice',
            id,
            text: el.byGuardrail ? 'Paused by the loop guard' : 'Stopped',
          });
          break;
        case 'notice':
          entries.push({
            type: 'notice',
            id,
            text: el.message,
            ...(el.tone ? { tone: el.tone } : {}),
          });
          break;
      }
    });
  });
  return { entries, queued };
}

/** What the agent is doing now, in a few words. */
function activityOf(a: UseRunReturn['liveActivity']): string | undefined {
  switch (a?.kind) {
    case 'retry':
      return `Retrying the model call (${a.attempt} of ${a.maxRetries})${
        a.error ? `: ${a.error.split('\n')[0]}` : ''
      }`;
    case 'waking':
      return 'Waking the agent';
    case 'sandbox':
      return 'Starting the sandbox';
    case 'tool': {
      const s = stepOf(acpCallOf(a.tool));
      return `${s.verb} ${commandParts(s)[0]}`.trim();
    }
    case 'thinking':
      return 'Thinking';
    default:
      return undefined;
  }
}

/** Whose budget stopped the run, by name or by its level; the ceiling's id is never shown. */
function budgetWhose(b: RunBudgetStop): string {
  if (b.owner_name) return `${b.owner_name}'s ${b.window} budget`;
  if (b.scope === 'run' || b.scope === 'delegator_run') return "this run's budget";
  return b.scope === 'tenant' ? "the tenant's budget" : "the agent's budget";
}

/** A title from a message is cut to this many characters, about one line of the header. */
const TITLE_MAX = 60;

/** The first line of a person's first message, which titles their run until its summary arrives. */
function firstLineOf(turns: RunChatState['turns'], run: RunWithAttribution | null): string {
  if (!run || run.started_by) return '';
  const first = turns.find((t) => t.type === 'human');
  if (first?.type !== 'human' || first.fromTrigger) return '';
  const line =
    first.content
      .split('\n')
      .find((l) => l.trim())
      ?.trim() ?? '';
  if (line.length <= TITLE_MAX) return line;
  // One character past the limit shows whether the last word ends there or runs on. A long token
  // such as a URL would leave little of the line, so it is cut mid-token instead.
  const atWord = line.slice(0, TITLE_MAX + 1).replace(/\s+\S*$/, '');
  return `${atWord.length >= TITLE_MAX / 2 ? atWord.slice(0, TITLE_MAX) : line.slice(0, TITLE_MAX)}…`;
}

/** Count native Skill calls once by tool ID, including retries with new IDs.
 * Bundle membership comes from the run snapshot, never the current catalog. */
function skillCalls(turns: RunChatState['turns']) {
  const calls = new Map<string, ToolCall>();
  for (const turn of turns) {
    if (turn.type !== 'agent') continue;
    for (const el of turn.elements) {
      if (el.kind !== 'tool' || el.tool.name !== 'Skill' || !el.tool.id) continue;
      const previous = calls.get(el.tool.id);
      if (previous?.status !== 'done' && previous?.status !== 'error') {
        calls.set(el.tool.id, el.tool);
      }
    }
  }
  const counts = new Map<string, NonNullable<RunSkillView['calls']>>();
  for (const call of calls.values()) {
    // Bundled folders retain their exact name. A qualified plugin may share a suffix.
    const name = call.input.skill;
    if (typeof name !== 'string') continue;
    const use = counts.get(name) ?? {
      attempts: 0,
      succeeded: 0,
      failed: 0,
      running: 0,
      stopped: 0,
    };
    use.attempts++;
    if (call.status === 'done') use.succeeded++;
    if (call.status === 'error') use.failed++;
    if (call.status === 'running') use.running++;
    if (call.status === 'stopped') use.stopped++;
    counts.set(name, use);
  }
  return counts;
}

/** The run's bundles with each skill's commit, or null for a skill that was not delivered. */
export function runBundles(
  skills: RunSkills | undefined,
  turns: RunChatState['turns'] = [],
): RunBundleView[] {
  if (!skills) return [];
  const counts = skillCalls(turns);
  const byKey = new Map(skills.skills.map((s) => [`${s.marketplace}:${s.path}`, s]));
  return skills.bundles.map((b) => ({
    name: b.name || b.slug,
    slug: b.slug,
    skills: b.skills.map((ref) => {
      const s = byKey.get(`${ref.marketplace}:${ref.path}`);
      return {
        name: s?.name || ref.path.split('/').pop()!,
        marketplace: ref.marketplace,
        path: ref.path,
        commit: s && !s.error && s.commit ? s.commit : null,
        ...(s?.name && s.commit && !s.error && counts.has(s.name)
          ? { calls: counts.get(s.name)! }
          : {}),
        ...(s?.error ? { reason: s.error } : {}),
      };
    }),
  }));
}

/**
 * The run page's view of the run. A live run's elapsed time is left at zero; the page sets it
 * from the clock, so a tick does not rebuild the transcript.
 */
export function toRunView(s: UseRunReturn): RunView {
  const { run, agentType } = s;
  const state = s.runState ?? run?.state;
  const startedAt = run?.started_at ?? run?.created_at ?? '';
  const endedAt =
    state !== undefined && ENDED.has(state) ? (run?.completed_at ?? undefined) : undefined;
  const limit = agentType?.budget?.per_run_limit_usd;
  const b = s.budgetStop;
  const u = run?.usage;
  const { entries, queued } = entriesOf(s.turns, run, s.isStreaming);
  const agentName = agentType?.name ?? run?.agent_name ?? 'Agent';
  const view: RunView = {
    id: s.runId,
    summary: run?.summary || firstLineOf(s.turns, run) || `${agentName} run`,
    agent: { name: agentName, slug: s.slug },
    // An agent with no framework recorded runs on Claude Code, the session manager's default.
    harness: agentType ? agentType.framework || 'claude-code' : '',
    model: agentType?.model_id ?? '',
    ...(state ? { state } : {}),
    startedAt,
    ...(endedAt ? { endedAt } : {}),
    durationMs: 0,
    sources: run?.sources ?? [],
    ...(agentType?.identity_mode === 'delegated'
      ? { actingFor: run?.created_by_name ?? run?.created_by ?? 'its starter' }
      : {}),
    spend: { usd: s.spentUsd, limitUsd: typeof limit === 'number' && limit > 0 ? limit : null },
    traceUrl: isSafeUrl(s.traceUrl) ? s.traceUrl : null,
    entries,
    queued,
    activity: activityOf(s.liveActivity),
    ...(run
      ? {
          record: {
            requests: u?.request_count ?? 0,
            inputTokens: u?.input_tokens ?? 0,
            outputTokens: u?.output_tokens ?? 0,
            cachedTokens: (u?.cache_read_tokens ?? 0) + (u?.cache_creation_tokens ?? 0),
            ...(s.sandbox
              ? { sandbox: { image: s.sandbox.image, environment: s.sandbox.environment } }
              : {}),
            connectors: (agentType?.connectors ?? []).map((c) => ({
              connection: c.connection,
              actions: c.actions,
            })),
            bundles: runBundles(run.skills, s.turns),
            skillsUnavailable: run.skills?.error === 'skills_unavailable',
          },
        }
      : {}),
    ...(b
      ? {
          budgetStop: {
            whose: budgetWhose(b),
            limitUsd: b.limit_usd,
            resets: b.resets_at ? fmtDateTime(b.resets_at) : '',
          },
        }
      : {}),
  };
  return view;
}

/** One of the agent's earlier runs, for the sessions pane. */
export interface EarlierRun {
  id: string;
  label: string;
  /** How long ago it started: "3h". */
  meta: string;
  running: boolean;
  /** The run ended in failure. */
  failed: boolean;
}

export function earlierRunsOf(runs: RunWithAttribution[]): EarlierRun[] {
  return runs.map((r) => ({
    id: r.id,
    label: r.summary || `Run ${r.id.slice(0, 8)}`,
    meta: relativeTime(r.created_at).replace(/ ago$/, ''),
    running: r.state === 'active' || r.state === 'starting',
    failed: r.state === 'failed',
  }));
}
