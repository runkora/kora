import { describe, expect, it } from 'vitest';
import type { RunEventSummary, RunSender, RunWithAttribution } from '@runkora/shared/api';
import type { UseRunReturn } from '../_hooks/use-run';
import type { HumanTurn, ToolCall, Turn } from '../_types';
import { triggerEventOf } from '../_components/trigger-event';
import { elapsedMs, participantsOf, stepOf, type Entry } from './run-view';
import { stateLabel } from '../_components/run-header';
import { acpCallOf, earlierRunsOf, entriesOf, runBundles, toRunView } from './to-run-view';
import {
  skillCallLabel,
  deliveredLabel,
  invocationLabel,
  notDeliveredReason,
} from '../_components/run-rail';

describe('runBundles', () => {
  it('counts distinct Skill calls across retries, duplicate events and overlapping bundles', () => {
    const call = (
      id: string,
      status: ToolCall['status'],
      skill = 'pdf',
      name = 'Skill',
    ): ToolCall => ({ id, name, input: { skill }, status, result: '' });
    const tools = [
      call('1', 'running'),
      call('1', 'done'),
      call('1', 'done'),
      call('2', 'error'),
      call('3', 'stopped'),
      call('4', 'running'),
      call('5', 'done', 'pdf', 'Read'),
      call('6', 'done', 'tdd'),
      call('7', 'done', 'unknown'),
      call('8', 'done', 'plugin:pdf'),
      call('9', 'done', 'PDF'),
    ];
    const turns: Turn[] = [
      {
        type: 'agent',
        id: 'turn',
        timestamp: '',
        elements: tools.map((tool) => ({ kind: 'tool', tool })),
      },
    ];
    const bundles = runBundles(skills, turns);
    expect(invocationLabel(bundles)).toBe('1 skill invoked across 2 of 2 bundles');
    expect(invocationLabel(runBundles(skills))).toBe('0 skills invoked across 0 of 2 bundles');
    const expected = { attempts: 4, succeeded: 1, failed: 1, running: 1, stopped: 1 };
    expect(skillCallLabel(expected, true)).toBe(
      '1 of 4 calls succeeded · 1 failed · 1 running · 1 stopped',
    );
    expect(skillCallLabel(expected, false)).toBe('');
    expect(bundles[0]!.skills[0]!.calls).toEqual(expected);
    expect(bundles[1]!.skills[0]!.calls).toEqual(expected);
    expect(bundles[0]!.skills[1]!.calls).toBeUndefined();
  });

  const skills = {
    bundles: [
      {
        slug: 'review',
        name: 'Review',
        skills: [
          { marketplace: 'team', path: 'skills/pdf' },
          { marketplace: 'partner', path: 'skills/tdd' },
        ],
      },
      { slug: 'docs', name: 'Docs', skills: [{ marketplace: 'team', path: 'skills/pdf' }] },
    ],
    skills: [
      { marketplace: 'team', path: 'skills/pdf', name: 'pdf', commit: 'abc1234def', bundles: [] },
      { marketplace: 'partner', path: 'skills/tdd', bundles: [], error: 'marketplace_unavailable' },
    ],
  };

  it('gives each skill its commit, or none when it was not delivered', () => {
    expect(runBundles(skills)[0]!.skills).toEqual([
      { name: 'pdf', marketplace: 'team', path: 'skills/pdf', commit: 'abc1234def' },
      {
        name: 'tdd',
        marketplace: 'partner',
        path: 'skills/tdd',
        commit: null,
        reason: 'marketplace_unavailable',
      },
    ]);
    expect(runBundles(undefined)).toEqual([]);
  });

  it('says why each skill was not delivered', () => {
    const skill = { name: 'tdd', marketplace: 'partner', path: 'skills/tdd', commit: null };
    expect(notDeliveredReason({ ...skill, reason: 'marketplace_unavailable' })).toBe(
      'Not delivered: partner unreachable',
    );
    expect(notDeliveredReason({ ...skill, reason: 'too_large' })).toBe(
      "Not delivered: the run's skills passed the size limit",
    );
    expect(notDeliveredReason({ ...skill, reason: 'skill_unavailable' })).toBe(
      "Not delivered: the skill's files could not be read",
    );
    expect(notDeliveredReason({ ...skill, reason: 'invalid_name' })).toBe(
      'Not delivered: invalid skill name',
    );
    expect(notDeliveredReason({ ...skill, reason: 'invalid_path' })).toBe(
      'Not delivered: invalid file path in the skill',
    );
    expect(notDeliveredReason({ ...skill, reason: 'duplicate_name' })).toBe(
      'Not delivered: another skill has the same name',
    );
    expect(notDeliveredReason(skill)).toBe('Not delivered');
    expect(notDeliveredReason({ ...skill, reason: 'something_new' })).toBe('Not delivered');
  });

  it('names a bundle by its slug when the run could not load its skills', () => {
    const unavailable = {
      bundles: [{ slug: 'code-review-kit', skills: [] }],
      skills: [],
      error: 'skills_unavailable',
    };
    expect(runBundles(unavailable)).toEqual([
      { name: 'code-review-kit', slug: 'code-review-kit', skills: [] },
    ]);
  });

  it('counts a skill in two bundles once', () => {
    expect(deliveredLabel(runBundles(skills))).toBe('1 of 2 skills');
    expect(deliveredLabel(runBundles(skills).slice(1))).toBe('1 skill');
  });
});

const RUN = {
  id: 'run-1',
  state: 'active',
  created_by: 'usr-1',
  created_by_name: 'Ada Lovelace',
  started_at: '2026-11-11T01:00:00Z',
  created_at: '2026-11-11T01:00:00Z',
  completed_at: null,
  sources: [],
} as unknown as RunWithAttribution;

const TRIGGERED = {
  ...RUN,
  started_by: { trigger_id: 't1', trigger_name: 'review-pr', trigger_kind: 'webhook' },
  sources: [
    { kind: 'trigger', url: 'https://github.com/o/r/pull/12', label: 'PR #12', provider: 'github' },
  ],
} as RunWithAttribution;

const human = (id: string, content: string, over: Partial<HumanTurn> = {}): HumanTurn => ({
  type: 'human',
  id,
  content,
  timestamp: '09:14:05',
  ...over,
});

const messages = (turns: Turn[], run: RunWithAttribution) =>
  entriesOf(turns, run, false).entries.filter(
    (e): e is Extract<Entry, { type: 'message' }> => e.type === 'message',
  );

const EVENT: RunEventSummary = {
  actor: { name: 'dev-reviewer', kind: 'person' },
  verb: 'commented on',
  object: { label: 'PR #12', url: 'https://github.com/o/r/pull/12' },
  quote: 'Can you check the empty slice?',
  preview: {
    title: 'Distance: return metres',
    facts: ['o/r #6', 'fix → main'],
    added: 17,
    removed: 3,
    status: { label: 'Open', tone: 'ok' },
  },
};

describe('messages', () => {
  it('names a person by the recorded sender', () => {
    const [m] = messages(
      [human('h1', 'hi', { sender: { id: 'u2', type: 'USER', name: 'Grace Hopper' } })],
      RUN,
    );
    expect(m.author).toEqual({ kind: 'person', name: 'Grace Hopper', id: 'u2' });
  });

  it('names the first message without a sender by the run starter, and later ones as unknown', () => {
    const [first, later] = messages([human('h1', 'start'), human('h2', 'more')], RUN);
    expect(first.author.name).toBe('Ada Lovelace');
    expect(later.author).toEqual({ kind: 'person', name: '', unrecorded: true });
  });

  it('reads the first message of a trigger-started run as the trigger, with its event', () => {
    const [m] = messages([human('h1', 'Review this.', { event: EVENT })], TRIGGERED);
    expect(m.author).toMatchObject({ kind: 'trigger', name: 'review-pr', via: 'webhook' });
    expect(m.event).toEqual({
      actor: EVENT.actor,
      verb: 'commented on',
      object: EVENT.object,
      quote: 'Can you check the empty slice?',
      unfurl: {
        icon: 'github',
        title: 'Distance: return metres',
        meta: ['o/r #6', 'fix → main'],
        diff: { added: 17, removed: 3 },
        status: { label: 'Open', tone: 'ok' },
      },
    });
  });

  it('marks a trigger message as joined and keeps its event', () => {
    const [, m] = messages(
      [human('h1', 'start'), human('h2', 'comment', { fromTrigger: 'mention', event: EVENT })],
      RUN,
    );
    expect(m).toMatchObject({ joined: true, author: { kind: 'trigger', name: 'mention' } });
    expect(triggerEventOf(m)).toMatchObject({ actor: { name: 'dev-reviewer' }, joined: true });
  });

  it('falls back to the prompt for a trigger message with no event', () => {
    const [m] = messages(
      [human('h1', 'A deploy finished. Check it.\n\nService: billing\nVersion: 2.14.0')],
      TRIGGERED,
    );
    expect(m.event).toBeUndefined();
    expect(triggerEventOf(m)).toMatchObject({
      actor: { name: 'review-pr', kind: 'system' },
      verb: 'received a webhook',
      unfurl: { title: 'A deploy finished.', meta: ['Service billing', 'Version 2.14.0'] },
    });
  });

  it('holds a message queued for the next step out of the thread', () => {
    const { entries, queued } = entriesOf(
      [human('h1', 'later', { delivery: 'queued' })],
      RUN,
      false,
    );
    expect(entries).toEqual([]);
    expect(queued).toEqual([{ id: 'h1', text: 'later' }]);
  });
});

const tool = (
  name: string,
  input: Record<string, unknown>,
  over: Partial<ToolCall> = {},
): ToolCall => ({
  id: name,
  name,
  input,
  status: 'done',
  result: '',
  ...over,
});

describe('tool calls', () => {
  it('reads a failed command with its exit code', () => {
    const step = stepOf(
      acpCallOf(
        tool('Bash', { command: 'make' }, { status: 'error', result: 'Exit code 2\nboom' }),
      ),
    );
    expect(step).toMatchObject({
      kind: 'execute',
      verb: 'Ran',
      target: 'make',
      status: 'failed',
      exitCode: 2,
      errorLine: 'boom',
    });
  });

  it('reads an edit as a diff of the file', () => {
    const step = stepOf(
      acpCallOf(
        tool('Edit', {
          file_path: '/workspaces/r1/a.go',
          old_string: 'x := 1',
          new_string: 'x := 2',
        }),
      ),
    );
    expect(step).toMatchObject({ kind: 'edit', target: 'a.go' });
    expect(step.diffs?.[0]).toMatchObject({ path: 'a.go', added: 1, removed: 1 });
  });

  it('marks a call policy refused as denied', () => {
    const step = stepOf(
      acpCallOf(tool('Bash', { command: 'curl https://example.com' }, { result: 'egress denied' })),
    );
    expect(step.status).toBe('denied');
  });

  it('reads the sandbox provision and an MCP call by their tool names', () => {
    expect(stepOf(acpCallOf(tool('mcp__runtime__provision_sandbox', {}))).kind).toBe('sandbox');
    expect(stepOf(acpCallOf(tool('runtime_provision_sandbox', {}))).kind).toBe('sandbox');
    expect(stepOf(acpCallOf(tool('mcp__github__get_pull_request', {})))).toMatchObject({
      kind: 'mcp',
      target: 'github · get_pull_request',
    });
  });

  it('reads TodoWrite as the plan', () => {
    const { entries } = entriesOf(
      [
        {
          type: 'agent',
          id: 'a1',
          timestamp: '',
          elements: [
            {
              kind: 'tool',
              tool: tool('TodoWrite', {
                todos: [
                  { content: 'Read the diff', status: 'completed' },
                  { content: 'Post a review', status: 'in_progress' },
                ],
              }),
            },
          ],
        },
      ],
      RUN,
      false,
    );
    expect(entries).toEqual([
      {
        type: 'plan',
        id: 'a1-0',
        plan: {
          items: [
            { text: 'Read the diff', status: 'done' },
            { text: 'Post a review', status: 'active' },
          ],
        },
      },
    ]);
  });
});

function hookState(over: Partial<UseRunReturn>): UseRunReturn {
  return {
    runId: 'run-1',
    slug: 'code-reviewer',
    runState: 'budget_exhausted',
    turns: [],
    spentUsd: 5,
    canSteer: true,
    loadError: null,
    stopError: null,
    traceUrl: null,
    run: { ...RUN, state: 'budget_exhausted', completed_at: '2026-11-11T01:04:05Z' },
    agentType: null,
    budgetStop: null,
    sandbox: null,
    earlierRuns: [],
    earlierRunsError: null,
    isStreaming: false,
    isPending: false,
    isBusy: false,
    isStarting: false,
    connectionStatus: 'open',
    liveActivity: null,
    addHumanMessage: () => {},
    interruptRun: () => {},
    reconnect: () => {},
    ...over,
  };
}

describe('budget stop', () => {
  it('names whose budget stopped the run, never its id', () => {
    const view = toRunView(
      hookState({
        budgetStop: {
          scope: 'principal',
          owner: 'spiffe://kora.example/ns/example/sa/code-reviewer',
          owner_name: 'Code Reviewer',
          window: 'monthly',
          limit_usd: 5,
          resets_at: '2026-12-01T00:00:00Z',
        },
      }),
    );
    expect(view.budgetStop).toMatchObject({ whose: "Code Reviewer's monthly budget", limitUsd: 5 });
    expect(view.budgetStop?.resets).not.toBe('');
  });

  it("names a per-run ceiling as this run's budget, with no reset", () => {
    const view = toRunView(
      hookState({
        budgetStop: {
          scope: 'run',
          owner: 'run-1',
          owner_name: '',
          window: 'run',
          limit_usd: 0.25,
        },
      }),
    );
    expect(view.budgetStop).toEqual({ whose: "this run's budget", limitUsd: 0.25, resets: '' });
  });

  it.each([
    ['delegator_run', "this run's budget"],
    ['tenant', "the tenant's budget"],
    ['role_pool', "the agent's budget"],
  ])('names a %s ceiling with no owner name by its level', (scope, whose) => {
    const view = toRunView(
      hookState({
        budgetStop: { scope, owner: 'id-1', owner_name: '', window: 'monthly', limit_usd: 5 },
      }),
    );
    expect(view.budgetStop?.whose).toBe(whose);
  });

  it('has no budget detail when the run recorded none', () => {
    const view = toRunView(hookState({}));
    expect(view.state).toBe('budget_exhausted');
    expect(view.budgetStop).toBeUndefined();
    expect(elapsedMs(view, 0)).toBe(245_000);
  });
});

describe('agents and previews', () => {
  it('reads an agent sender as an agent', () => {
    const [, m] = messages(
      [
        human('h1', 'start'),
        human('h2', 'hi', { sender: { id: 'a1', type: 'AGENT', name: 'Planner' } }),
      ],
      RUN,
    );
    expect(m.author).toEqual({ kind: 'agent', name: 'Planner', id: 'a1' });
  });

  it('draws no preview that only repeats the object', () => {
    const fired: RunEventSummary = {
      actor: { name: 'Sam', kind: 'person' },
      verb: 'fired',
      object: { label: 'refresh-index' },
      preview: { title: 'refresh-index' },
    };
    const [m] = messages([human('h1', 'go', { event: fired })], TRIGGERED);
    expect(m.event?.unfurl).toBeUndefined();
  });

  it('carries a cut result through to the step', () => {
    const step = stepOf(
      acpCallOf(
        tool('Read', { file_path: 'a' }, { result: 'x', truncated: true, originalBytes: 200_000 }),
      ),
    );
    expect(step.truncated).toEqual({ originalBytes: 200_000 });
  });

  it('runs an agent with no framework recorded on Claude Code', () => {
    const view = toRunView(
      hookState({ agentType: { framework: '' } as unknown as UseRunReturn['agentType'] }),
    );
    expect(view.harness).toBe('claude-code');
  });
});

describe('trigger fallback', () => {
  it('claims no kind for a trigger message whose kind is unknown', () => {
    const [, m] = messages(
      [human('h1', 'start'), human('h2', 'Look at this.', { fromTrigger: 'route' })],
      RUN,
    );
    expect(triggerEventOf(m)).toMatchObject({ verb: 'sent a message', actor: { icon: 'zap' } });
  });
});

describe('activity', () => {
  it('says why the model call is being retried', () => {
    const view = toRunView(
      hookState({
        runState: 'active',
        liveActivity: {
          kind: 'retry',
          attempt: 2,
          maxRetries: 5,
          error: 'authentication_failed\nmore',
        },
      }),
    );
    expect(view.activity).toBe('Retrying the model call (2 of 5): authentication_failed');
  });
});

describe('people', () => {
  it('lists the person behind a trigger, senders, and triggers with no person', () => {
    const turns: Turn[] = [
      human('h1', 'start', { event: EVENT }),
      human('h2', 'steer', { sender: { id: 'u2', type: 'USER', name: 'Grace Hopper' } }),
      human('h3', 'again', { sender: { id: 'u2', type: 'USER', name: 'Grace Hopper' } }),
      human('h4', 'ci failed', { fromTrigger: 'ci-failed' }),
      human('h5', 'from before senders were recorded'),
      human('h6', 'checked', { sender: { id: 'a1', type: 'AGENT', name: 'Planner' } }),
    ];
    const view = toRunView(hookState({ runState: 'active', turns, run: TRIGGERED }));
    expect(participantsOf(view)).toEqual([
      {
        id: 'actor:dev-reviewer',
        name: 'dev-reviewer',
        kind: 'person',
        details: ['Started the run from GitHub'],
        outside: 'GitHub',
      },
      { id: 'id:u2', name: 'Grace Hopper', kind: 'person', details: ['2 messages'] },
      {
        id: 'trigger:ci-failed',
        name: 'ci-failed',
        kind: 'trigger',
        details: ['1 message from GitHub'],
      },
      { id: 'id:a1', name: 'Planner', kind: 'agent', details: ['1 message'] },
    ]);
  });

  /** An event a person named `actor` caused. */
  const eventBy = (actor: string): RunEventSummary => ({
    ...EVENT,
    actor: { name: actor, kind: 'person' },
  });

  /** The people of a run the sender started with `first`, followed by `later` messages. */
  const people = (sender: RunSender, first: RunEventSummary | null, later: Turn[] = []) => {
    const run = { ...TRIGGERED, started_by: { ...TRIGGERED.started_by!, sender } };
    const turns: Turn[] = [human('h1', 'start', first ? { event: first } : {}), ...later];
    return participantsOf(toRunView(hookState({ runState: 'active', turns, run })));
  };
  const joined = (id: string, actor: string) =>
    human(id, 'again', { fromTrigger: 'review-pr', event: eventBy(actor) });
  const DANA = { external_id: 'U04', name: 'dana', user_id: 'u9', user_name: 'Dana Lee' };

  const startedFromGitHub = { kind: 'person', details: ['Started the run from GitHub'] };
  const starters: [string, RunSender, RunEventSummary | null, object][] = [
    [
      'a linked sender by its person',
      { ...DANA, match: 'link' },
      eventBy('U04'),
      { id: 'id:u9', name: 'Dana Lee', ...startedFromGitHub },
    ],
    [
      'a sender linked by email by its person',
      { ...DANA, match: 'email' },
      eventBy('U04'),
      { id: 'id:u9', name: 'Dana Lee', ...startedFromGitHub },
    ],
    [
      'an unmatched sender by its outside name and account',
      { external_id: 'U04', name: 'dana', match: 'none' },
      eventBy('U04'),
      { id: 'ext:U04', name: 'dana', ...startedFromGitHub, outside: 'GitHub' },
    ],
    [
      'a matched person with no display name by the outside account',
      { external_id: 'U04', name: 'dana', user_id: 'u9', match: 'link' },
      null,
      { id: 'id:u9', name: 'dana', ...startedFromGitHub },
    ],
  ];

  it.each(starters)('names %s as who started the run', (_label, sender, first, want) => {
    expect(people(sender, first)).toEqual([want]);
  });

  it('names a sender with no name by its provider, never by the outside id', () => {
    const sender: RunSender = { external_id: 'U04DANA01', match: 'none' };
    const slack = {
      ...TRIGGERED,
      started_by: { ...TRIGGERED.started_by!, sender },
      sources: [
        { kind: 'trigger', url: 'https://example.slack.com/1', label: 't', provider: 'slack' },
      ],
    } as RunWithAttribution;
    // A later Slack event that carries the starter's id counts as the starter.
    const turns: Turn[] = [
      human('h1', 'start', { event: eventBy('U04DANA01') }),
      human('h2', 'again', {
        fromTrigger: 'review-pr',
        event: { ...EVENT, actor: { name: 'U04DANA01', kind: 'person', external_id: 'U04DANA01' } },
      }),
    ];
    const ps = participantsOf(toRunView(hookState({ runState: 'active', turns, run: slack })));
    expect(ps).toEqual([
      {
        id: 'ext:U04DANA01',
        name: 'Slack account',
        kind: 'person',
        details: ['Started the run from Slack', '2 messages'],
        unnamed: true,
        outside: 'Slack',
      },
    ]);
    expect(people(sender, EVENT)[0]?.name).toBe('GitHub account');
    const noProvider = {
      ...TRIGGERED,
      started_by: { ...TRIGGERED.started_by!, sender },
      sources: [],
    };
    expect(
      participantsOf(
        toRunView(
          hookState({ runState: 'active', turns: [human('h1', 'start')], run: noProvider }),
        ),
      )[0]?.name,
    ).toBe('Outside account');
  });

  it('names a joined Slack account with no recorded sender by its provider, never its id', () => {
    const slack = {
      ...TRIGGERED,
      started_by: { ...TRIGGERED.started_by!, sender: { ...DANA, match: 'link' } },
      sources: [
        { kind: 'trigger', url: 'https://example.slack.com/1', label: 't', provider: 'slack' },
      ],
    } as RunWithAttribution;
    const joinedBy = (id: string, actor: RunEventSummary['actor']) =>
      human(id, 'again', { fromTrigger: 'review-pr', event: { ...EVENT, actor } });
    const turns: Turn[] = [
      human('h1', 'start', { event: eventBy('U04') }),
      joinedBy('h2', { name: 'U05GRACE', kind: 'person', external_id: 'U05GRACE' }),
      joinedBy('h3', { name: 'U06ALAN', kind: 'person' }),
    ];
    const ps = participantsOf(toRunView(hookState({ runState: 'active', turns, run: slack })));
    expect(ps.slice(1).map((p) => [p.name, p.unnamed, p.outside])).toEqual([
      ['Slack account', true, 'Slack'],
      ['Slack account', true, 'Slack'],
    ]);
  });

  it("counts a later event that carries the starter's outside id as the starter, whatever its name", () => {
    const by = (name: string, external_id?: string) =>
      human(`h-${name}-${external_id}`, 'again', {
        fromTrigger: 'review-pr',
        event: { ...EVENT, actor: { name, kind: 'person', external_id } },
      });
    const sender: RunSender = {
      external_id: '4821',
      name: 'dana-example',
      user_id: 'u9',
      user_name: 'Dana Lee',
      match: 'link',
    };
    const ps = people(sender, EVENT, [by('dana-renamed', '4821'), by('4821', '9377'), by('4821')]);
    expect(ps).toEqual([
      {
        id: 'id:u9',
        name: 'Dana Lee',
        kind: 'person',
        details: ['Started the run from GitHub', '2 messages'],
      },
      // Named like the starter's id, and a different account by its own.
      {
        id: 'ext:9377',
        name: '4821',
        kind: 'person',
        details: ['1 message from GitHub'],
        outside: 'GitHub',
      },
      // Named like the starter's id with no id of its own: not the starter.
      {
        id: 'actor:4821',
        name: '4821',
        kind: 'person',
        details: ['1 message from GitHub'],
        outside: 'GitHub',
      },
    ]);
  });

  it('keeps an outside account named like a person apart from them, and unrecognized', () => {
    const dana = { id: 'u9', type: 'USER', name: 'Dana Lee' };
    const ps = people({ external_id: 'U77', name: 'Dana Lee', match: 'none' }, eventBy('U77'), [
      human('h2', 'steer', { sender: dana }),
      joined('h3', 'Dana Lee'),
    ]);
    expect(ps).toEqual([
      {
        id: 'ext:U77',
        name: 'Dana Lee',
        kind: 'person',
        details: ['Started the run from GitHub'],
        outside: 'GitHub',
      },
      { id: 'id:u9', name: 'Dana Lee', kind: 'person', details: ['1 message'] },
      {
        id: 'actor:Dana Lee',
        name: 'Dana Lee',
        kind: 'person',
        details: ['1 message from GitHub'],
        outside: 'GitHub',
      },
    ]);
  });

  it('counts a matched person steering from the page as the same person', () => {
    const ps = people({ ...DANA, match: 'link' }, null, [
      human('h2', 'steer', { sender: { id: 'u9', type: 'USER', name: 'Dana Lee' } }),
    ]);
    expect(ps).toEqual([
      {
        id: 'id:u9',
        name: 'Dana Lee',
        kind: 'person',
        details: ['Started the run from GitHub', '2 messages'],
      },
    ]);
  });

  it('names the matched person first on the events of their outside account', () => {
    const run = {
      ...TRIGGERED,
      started_by: { ...TRIGGERED.started_by!, sender: { ...DANA, match: 'link' as const } },
    };
    const by = (id: string, external_id?: string) =>
      human(id, 'again', {
        fromTrigger: 'review-pr',
        event: { ...EVENT, actor: { name: 'dana', kind: 'person', external_id } },
      });
    const [first, same, other, unknown] = messages(
      [
        human('h1', 'start', { event: eventBy('dana') }),
        by('h2', 'U04'),
        by('h3', 'U99'),
        by('h4'),
      ],
      run,
    );
    expect(first.event?.actor.name).toBe('Dana Lee (dana)');
    expect(same.event?.actor.name).toBe('Dana Lee (dana)');
    // Another account, and a later event with no account id, keep the outside name.
    expect(other.event?.actor.name).toBe('dana');
    expect(unknown.event?.actor.name).toBe('dana');
  });

  it('lists the sender of a joined message among the people, and names the person first on its event', () => {
    const maya: RunSender = {
      external_id: 'U07',
      name: 'mchen',
      user_id: 'u7',
      user_name: 'Maya Chen',
      match: 'link',
    };
    const joinedByMaya = human('h2', 'again', {
      fromTrigger: 'review-pr',
      triggerSender: maya,
      event: { ...EVENT, actor: { name: 'mchen', kind: 'person', external_id: 'U07' } },
    });
    const ps = people({ ...DANA, match: 'link' }, null, [joinedByMaya]);
    expect(ps).toEqual([
      {
        id: 'id:u9',
        name: 'Dana Lee',
        kind: 'person',
        details: ['Started the run from GitHub'],
      },
      {
        id: 'id:u7',
        name: 'Maya Chen',
        kind: 'person',
        details: ['1 message from GitHub'],
      },
    ]);
    const run = {
      ...TRIGGERED,
      started_by: { ...TRIGGERED.started_by!, sender: { ...DANA, match: 'link' as const } },
    };
    const [, later] = messages([human('h1', 'start'), joinedByMaya], run);
    expect(later.event?.actor.name).toBe('Maya Chen (mchen)');
  });

  it("names a joined message's provider from its own sender", () => {
    const fromSlack = human('h2', 'again', {
      fromTrigger: 'slack-mention',
      triggerSender: { external_id: 'U07', match: 'none', provider: 'slack' },
    });
    const ps = people({ ...DANA, match: 'link' }, null, [fromSlack]);
    expect(ps[1]).toEqual({
      id: 'ext:U07',
      name: 'Slack account',
      kind: 'person',
      details: ['1 message from Slack'],
      unnamed: true,
      outside: 'Slack',
    });
  });
});

describe('run state', () => {
  it('is unknown, with no label, until the stream or the run reports one', () => {
    const view = toRunView(hookState({ runState: null, run: null }));
    expect(view.state).toBeUndefined();
    expect(stateLabel(view)).toBeNull();
  });

  it.each(['pending', 'starting'] as const)('reads "Starting" for a %s run', (state) => {
    const view = toRunView(hookState({ runState: state, run: null }));
    expect(stateLabel(view)?.label).toBe('Starting');
  });

  it('takes the fetched run state when the stream has none', () => {
    const view = toRunView(
      hookState({ runState: null, run: { ...RUN, state: 'completed' } as RunWithAttribution }),
    );
    expect(stateLabel(view)?.label).toBe('Completed');
  });
});

describe('title', () => {
  const ask = human('h1', '\nAdd retries to the relay\nThree attempts with backoff.');

  it('is the first line of the first message until the run has a summary', () => {
    expect(toRunView(hookState({ turns: [ask] })).summary).toBe('Add retries to the relay');
  });

  it('cuts a long first line at a word, about one line of the header', () => {
    const long = human('h1', "Add retries to the webhook relay's outbound calls: three attempts");
    expect(toRunView(hookState({ turns: [long] })).summary).toBe(
      "Add retries to the webhook relay's outbound calls: three…",
    );
  });

  it('cuts a line with no spaces at the limit', () => {
    const line = 'x'.repeat(80);
    expect(toRunView(hookState({ turns: [human('h1', line)] })).summary).toBe(`${'x'.repeat(60)}…`);
  });

  it('cuts a long URL after a short word mid-token, so the title keeps most of the line', () => {
    const line = `Fix https://github.com/example-org/repo/pull/1234/files#diff-${'a'.repeat(40)}`;
    expect(toRunView(hookState({ turns: [human('h1', line)] })).summary).toBe(
      `${line.slice(0, 60)}…`,
    );
  });

  it('keeps a word that ends exactly at the limit', () => {
    const line = `${'a'.repeat(55)} word next`;
    expect(toRunView(hookState({ turns: [human('h1', line)] })).summary).toBe(
      `${'a'.repeat(55)} word…`,
    );
  });

  it('is the summary once the run has one', () => {
    const run = { ...RUN, summary: 'Retry the relay calls' } as RunWithAttribution;
    expect(toRunView(hookState({ turns: [ask], run })).summary).toBe('Retry the relay calls');
  });

  it('keeps the agent fallback for a run a trigger started', () => {
    expect(toRunView(hookState({ turns: [ask], run: TRIGGERED })).summary).toBe('Agent run');
  });

  it('keeps the agent fallback until the run record loads', () => {
    expect(toRunView(hookState({ turns: [ask], run: null })).summary).toBe('Agent run');
  });
});

describe('earlierRunsOf', () => {
  it('marks a failed run and a working run', () => {
    const run = (id: string, state: RunWithAttribution['state']) =>
      ({ id, state, created_at: '2026-10-14T08:00:00Z', summary: id }) as RunWithAttribution;
    const got = earlierRunsOf([run('a', 'failed'), run('b', 'active'), run('c', 'completed')]);
    expect(got.map((r) => [r.id, r.failed, r.running])).toEqual([
      ['a', true, false],
      ['b', false, true],
      ['c', false, false],
    ]);
  });
});
