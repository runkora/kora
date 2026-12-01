import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';

import { chatKind, webhookKind } from './webhook';
import { initialState } from '../wizard-state';
import { NEW_SOURCE } from '../types';
import { EMPTY_GENERIC_DRAFT } from '../../../_lib/generic-source';
import type { TriggerWizardSource, WizardContext } from '../types';

const CONTEXT: WizardContext = {
  agents: [{ id: 'at-1', slug: 'coder', name: 'Coder' }],
  sources: [
    { id: 'src-1', name: 'prod-alertmanager', provider: 'alertmanager', category: 'webhook' },
  ],
  ingestHost: 'local.runkora.io:8443',
};

const GITHUB_SOURCE: TriggerWizardSource = {
  id: 'src-7',
  name: 'github-example-org',
  provider: 'github',
  category: 'webhook',
  integration: 'github-example-org',
};

function renderDone(props: { endpoint?: string; secret?: string }) {
  const state = initialState(webhookKind, CONTEXT.sources);
  const DoneContent = webhookKind.doneContent;
  return render(<DoneContent state={state} context={CONTEXT} triggerId="trg-1" {...props} />);
}

describe('webhook DoneContent', () => {
  it('shows the required application/json content type beside a new source secret', () => {
    renderDone({ endpoint: 'https://runkora.test/api/v1/webhooks/src-1', secret: 'whsec_abc' });
    expect(screen.getByText('application/json')).toBeInTheDocument();
    expect(screen.getByText(/content type/, { selector: 'span' })).toBeInTheDocument();
  });

  it('shows the content type when reusing an existing source without a secret', () => {
    renderDone({ endpoint: 'https://runkora.test/api/v1/webhooks/src-1' });
    expect(screen.getByText('application/json')).toBeInTheDocument();
  });

  it('names no provider in its own wording', () => {
    renderDone({ endpoint: 'https://runkora.test/api/v1/webhooks/src-1', secret: 'whsec_abc' });
    expect(screen.queryByText(/Slack/)).toBeNull();
  });

  it('renders nothing without an endpoint', () => {
    const { container } = renderDone({});
    expect(container).toBeEmptyDOMElement();
  });
  it('says a pasted generic secret verifies deliveries, and shows none', () => {
    const state = {
      ...initialState(webhookKind, CONTEXT.sources),
      sourceChoice: NEW_SOURCE,
      newSourceProvider: 'generic',
      newSourceGeneric: {
        ...EMPTY_GENERIC_DRAFT,
        method: 'hmac_sha256' as const,
        secretChoice: 'paste' as const,
      },
    };
    const DoneContent = webhookKind.doneContent;
    render(
      <DoneContent
        state={state}
        context={CONTEXT}
        triggerId="trg-1"
        endpoint="https://runkora.test/api/v1/webhooks/src-1"
      />,
    );
    expect(screen.getByText(/verified with the secret you pasted/)).toBeInTheDocument();
    expect(screen.queryByText(/shown when the source was created/)).toBeNull();
  });

  it('says an Integration source is wired through it, with no URL or secret to set', () => {
    const sources = [GITHUB_SOURCE];
    const DoneContent = webhookKind.doneContent;
    render(
      <DoneContent
        state={{ ...initialState(webhookKind, sources), sourceChoice: GITHUB_SOURCE.id }}
        context={{ ...CONTEXT, sources }}
        triggerId="trg-1"
        endpoint="https://runkora.test/api/v1/webhooks/src-7"
      />,
    );
    expect(
      screen.getByText('Wired through the github-example-org Integration.'),
    ).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Open integration' })).toHaveAttribute(
      'href',
      '/integrations/github-example-org',
    );
    expect(screen.queryByText('application/json')).toBeNull();
    expect(screen.queryByText(/webhook settings/)).toBeNull();
  });
});

const CHAT_PATHS = [
  'text',
  'platform',
  'user.id',
  'conversation.id',
  'thread.id',
  'workspace.id',
  'meta.event_type',
  'meta.delivery_id',
  'meta.source',
];

const SLACK_SOURCE: TriggerWizardSource = {
  id: 'src-9',
  name: 'slack-example-org',
  provider: 'slack',
  category: 'chat',
  integration: 'slack-example-org',
};

describe('chat DoneContent', () => {
  const DoneContent = chatKind.doneContent;
  const endpoint = 'https://runkora.test/api/v1/webhooks/src-9';

  it('says the Slack Integration wires the source and asks for the bot in the channels', () => {
    const sources = [SLACK_SOURCE];
    render(
      <DoneContent
        state={{ ...initialState(chatKind, sources), sourceChoice: 'src-9' }}
        context={{ ...CONTEXT, sources }}
        triggerId="trg-1"
        endpoint={endpoint}
      />,
    );
    expect(
      screen.getByText('Wired through the slack-example-org Integration.'),
    ).toBeInTheDocument();
    expect(screen.getByText(/Invite the bot to the channels/)).toBeInTheDocument();
    expect(screen.queryByText(endpoint)).toBeNull();
    expect(screen.queryByText(/Event Subscriptions/)).toBeNull();
    expect(screen.queryByText(/secret/)).toBeNull();
  });

  it('renders nothing without an endpoint', () => {
    const { container } = render(
      <DoneContent state={initialState(chatKind, [])} context={CONTEXT} triggerId="trg-1" />,
    );
    expect(container).toBeEmptyDOMElement();
  });
});

describe('chat validation, review and draft', () => {
  const validate = chatKind.steps[0]!.validate;
  const ready = {
    ...initialState(chatKind, [SLACK_SOURCE]),
    name: 'ask',
    promptTemplate: 'Answer {{ text }}',
    eventFields: CHAT_PATHS,
  };

  it('asks for the message to listen for', () => {
    expect(validate(ready, CONTEXT)).toEqual({
      valid: false,
      hint: 'Choose the message this trigger listens for.',
    });
    expect(validate({ ...ready, eventType: 'mention' }, CONTEXT).valid).toBe(true);
  });

  it('waits for the message fields before it lets the step pass', () => {
    expect(validate({ ...ready, eventType: 'mention', eventFields: null }, CONTEXT)).toEqual({
      valid: false,
      hint: 'Loading the message fields…',
    });
    expect(
      validate(
        { ...ready, eventType: 'mention', eventFields: null, eventFieldsFailed: true },
        CONTEXT,
      ),
    ).toEqual({
      valid: false,
      hint: 'Could not load the message fields. Close the wizard and open it again to retry.',
    });
  });

  it('names the first placeholder or filter field that is not a chat field', () => {
    const at = (overrides: Partial<typeof ready>) =>
      validate({ ...ready, eventType: 'mention', ...overrides }, CONTEXT);
    expect(at({ promptTemplate: 'Answer {{ event.text }}' })).toEqual({
      valid: false,
      hint: 'event.text is not a field of this message. Use one listed under Insert field.',
    });
    // A parent renders every key under it, so the backend refuses it too.
    expect(at({ promptTemplate: 'From {{ user }}' }).hint).toMatch(/^user is not a field/);
    expect(at({ filters: [{ field: 'channel', values: 'C1' }] }).hint).toMatch(
      /^channel is not a field/,
    );
    expect(
      at({
        promptTemplate: '{{ text }} {{user.id}} {{ meta.event_type }}',
        filters: [{ field: 'conversation.id', values: 'C1' }],
      }).valid,
    ).toBe(true);
  });

  it('never checks a webhook trigger against the chat fields', () => {
    const webhook = webhookKind.steps[0]!.validate;
    expect(
      webhook(
        {
          ...initialState(webhookKind, CONTEXT.sources),
          name: 'gh',
          eventType: 'push',
          promptTemplate: '{{ anything.at.all }}',
        },
        CONTEXT,
      ).valid,
    ).toBe(true);
  });

  it('asks for a source when none is chosen', () => {
    expect(validate({ ...ready, sourceChoice: '' }, CONTEXT)).toEqual({
      valid: false,
      hint: 'Choose where messages come from.',
    });
  });

  it('shows the event by its label on review', () => {
    const rows = chatKind.summarize({ ...ready, eventType: 'direct_message' }, CONTEXT);
    expect(rows).toEqual(expect.arrayContaining([{ key: 'Event', value: 'Direct message' }]));
  });

  it('puts sender ids on the draft', () => {
    expect(
      chatKind.draftPatch({
        ...ready,
        eventType: 'mention',
        senders: { ids: 'U012AB3CD U045EF6GH', roles: [] },
      }).senderRestriction,
    ).toEqual({ ids: ['U012AB3CD', 'U045EF6GH'], roles: [] });
  });

  it('gives a conversation key example per event', () => {
    expect(chatKind.coalesceKeyExample?.('mention')).toBe('{{ conversation.id }}:{{ thread.id }}');
    expect(chatKind.coalesceKeyExample?.('direct_message')).toBe('{{ conversation.id }}');
    expect(webhookKind.coalesceKeyExample).toBeUndefined();
  });
});

describe('webhook validation and draft', () => {
  const validate = webhookKind.steps[0]!.validate;
  const ready = {
    ...initialState(webhookKind, CONTEXT.sources),
    name: 'gh',
    promptTemplate: 'go',
  };

  it('requires an event type', () => {
    expect(validate(ready, CONTEXT)).toEqual({
      valid: false,
      hint: 'Choose the event this trigger listens for.',
    });
    expect(validate({ ...ready, eventType: 'push' }, CONTEXT).valid).toBe(true);
  });

  it('puts the sender restriction on the draft only when something is set', () => {
    expect(webhookKind.draftPatch({ ...ready, eventType: 'push' })).not.toHaveProperty(
      'senderRestriction',
    );
    expect(
      webhookKind.draftPatch({
        ...ready,
        eventType: 'push',
        senders: { ids: 'octocat, hubot octocat', roles: ['MEMBER'] },
      }).senderRestriction,
    ).toEqual({ ids: ['octocat', 'hubot'], roles: ['MEMBER'] });
  });

  it('splits is and contains rows between the two filter maps', () => {
    const patch = webhookKind.draftPatch({
      ...ready,
      eventType: 'issue_comment',
      filters: [
        { field: 'action', values: 'created' },
        { field: 'comment.body', operator: 'contains', values: '@kora-agent' },
      ],
    });
    expect(patch.matchCondition).toEqual({ action: ['created'] });
    expect(patch.matchContains).toEqual({ 'comment.body': ['@kora-agent'] });
  });

  it('never sends a signing secret for a provider that generates one', () => {
    const alerts = {
      ...ready,
      eventType: 'alert.firing',
      sourceChoice: NEW_SOURCE,
      newSourceName: 'prod alerts',
      newSourceProvider: 'alertmanager',
      newSourceSecret: 'left over',
    };
    expect(webhookKind.draftPatch(alerts).source).toEqual({
      newName: 'prod alerts',
      provider: 'alertmanager',
    });
  });

  it('summarises the senders for review', () => {
    const rows = webhookKind.summarize(
      { ...ready, eventType: 'push', senders: { ids: '', roles: ['OWNER'] } },
      CONTEXT,
    );
    expect(rows).toEqual(expect.arrayContaining([{ key: 'Senders', value: 'OWNER', mono: true }]));
  });
});
