'use client';

import { useEffect } from 'react';

/** @tier 3 · triggers-scoped. The webhook and chat command kinds: an external
 * system posts a signed event to a kora endpoint. One module, two registry
 * entries told apart by the source category the API reports. Step, review
 * rows, draft, done block. */

import Link from 'next/link';
import {
  Anchor,
  CopyButton,
  FormField,
  Grid,
  Icon,
  Input,
  RadioCard,
  RadioGroup,
  SectionLabel,
  Stack,
  Text,
  FieldRow,
} from '@runkora/hades';
import { useBrand } from '@runkora/theme/brand-provider';
import { useIntegrationSummaries } from '@runkora/components';
import { APP_ROUTES } from '@runkora/lib/routing';
import type { SourceCategory } from '../../../_types';
import {
  describeMatchCondition,
  matchConditionFrom,
  matchContainsFrom,
  coalesceDraftOf,
  coalesceFrom,
  senderRestrictionFrom,
  splitIds,
  unknownFieldHint,
  VALID,
  validateFilters,
  validateNamedPromptStep,
} from '../wizard-state';
import { PromptField, TriggerNameField } from '../../trigger-fields';
import { schemaCatalog } from '../field-catalog';
import { EventFiltersSection } from '../../event-filters-section';
import { DataBlockPreview } from '../../data-block-preview';
import { SenderRestrictionEditor } from '../../sender-restriction-editor';
import { useSourceCatalog } from '../../use-source-catalog';
import { IntegrationNote, sourceDescription } from '../../integration-source';
import { endpointFor } from '../../../_lib/endpoints';
import {
  chatConversationKey,
  chatEventLabel,
  firstUnknownChatField,
  placeholderKeys,
} from '../../../_lib/chat';
import { NEW_SOURCE_PROVIDERS, providerName, SENDER_ID_EXAMPLE } from '../../../_lib/providers';
import {
  defaultEventType,
  fixedEventType,
  GENERIC_PROVIDER,
  genericConfigFrom,
  genericDraftHint,
  pastesSecret,
  VERIFICATION_METHODS,
} from '../../../_lib/generic-source';
import { GenericSourceSetup } from './generic-source-setup';
import { NEW_SOURCE } from '../types';
import type {
  DoneContentProps,
  StepComponentProps,
  TriggerKindDefinition,
  WizardContext,
  WizardState,
} from '../types';

// A new source or provider has its own events, fields and senders.
const RESET_EVENT = {
  eventType: '',
  eventFields: null,
  eventFieldsFailed: false,
  filters: [],
  senders: { ids: '', roles: [] },
};

/** The copy that differs between the two kinds. */
interface SourceKindCopy {
  namePlaceholder: string;
  nameHint: string;
  sourceLabel: string;
  sourceHelp: (productName: string) => string;
  filtersHelp: string;
  promptPlaceholder: string;
  /** What arrives on the source, in prompt and validation copy. */
  arrivals: string;
}

// Example prompt for sources with no schema. It uses the meta fields every delivery carries.
const GENERIC_PROMPT_PLACEHOLDER =
  'Handle the {{ meta.event_type }} delivery from {{ meta.source }}.';

const COPY: Record<SourceCategory, SourceKindCopy> = {
  webhook: {
    namePlaceholder: 'triage-alerts',
    nameHint: 'Shown in the triggers list and on every delivery.',
    sourceLabel: 'Webhook source',
    sourceHelp: (productName) =>
      `The ${productName} endpoint your provider posts events to. Triggers listen on a source; several triggers can share one.`,
    filtersHelp: 'Only deliveries matching every filter start a run. Values are alternatives.',
    promptPlaceholder: GENERIC_PROMPT_PLACEHOLDER,
    arrivals: 'deliveries',
  },
  chat: {
    namePlaceholder: 'answer-mentions',
    nameHint: 'Shown in the triggers list and on every message it receives.',
    sourceLabel: 'Chat source',
    sourceHelp: (productName) =>
      `The chat app that sends messages to ${productName}. Triggers listen on a source; several triggers can share one.`,
    filtersHelp:
      'Only messages matching every filter start a run. A filter on conversation.id limits it to chosen channels. Values are alternatives.',
    promptPlaceholder:
      'Answer {{ text }} from {{ user.id }}. Reply in thread {{ thread.id }} of conversation {{ conversation.id }}.',
    arrivals: 'messages',
  },
};

/** The provider whose schema the step reads: the chosen source's, or the new source's. */
function catalogProvider(state: WizardState, sources: { id: string; provider: string }[]) {
  if (state.sourceChoice === NEW_SOURCE) return state.newSourceProvider;
  return sources.find((s) => s.id === state.sourceChoice)?.provider ?? '';
}

/** The sources a kind lists: those of its category. */
function ownSources(context: WizardContext, category: SourceCategory) {
  return context.sources.filter((s) => s.category === category);
}

/**
 * The event type a trigger starts with on a source: `webhook` for a generic
 * source that has no event type location, since every delivery carries it.
 */
function startingEventType(
  state: WizardState,
  sources: { id: string; provider: string; config?: Record<string, unknown> }[],
  sourceChoice: string,
  provider: string,
): string {
  if (sourceChoice === NEW_SOURCE)
    return provider === GENERIC_PROVIDER
      ? defaultEventType(state.newSourceGeneric.eventLocation)
      : '';
  const source = sources.find((s) => s.id === sourceChoice);
  return source === undefined ? '' : (fixedEventType(source.provider, source.config) ?? '');
}

function categoryOf(definition: TriggerKindDefinition): SourceCategory {
  return definition.sourceCategory ?? 'webhook';
}

/** A link to the Integrations page, where GitHub, Slack, Plane, GitLab and Atlassian sources come from. */
function IntegrationsLink() {
  return (
    <Anchor asChild size="inherit">
      <Link href={APP_ROUTES.integrations.list}>Integrations</Link>
    </Anchor>
  );
}

function StepSource({ state, patch, context, definition }: StepComponentProps) {
  const { ingestHost } = context;
  const category = categoryOf(definition);
  const copy = COPY[category];
  const sources = ownSources(context, category);
  const chosen = sources.find((s) => s.id === state.sourceChoice);
  const { productName } = useBrand();
  const integrations = useIntegrationSummaries();
  // A chat source comes from a declared Integration. The wizard creates none.
  const createsSources = category === 'webhook';
  const catalog = useSourceCatalog(
    catalogProvider(state, sources),
    state.sourceChoice === NEW_SOURCE ? '' : state.sourceChoice,
    state.eventType,
  );
  const fields = schemaCatalog(catalog.fields);
  // A generic source has no schema: event types and field paths are typed.
  const schemaless = category === 'webhook' && catalog.schemaless;
  const chooseSource = (sourceChoice: string) =>
    patch({
      sourceChoice,
      ...RESET_EVENT,
      eventType: startingEventType(state, sources, sourceChoice, state.newSourceProvider),
    });
  const chooseProvider = (provider: string) =>
    patch({
      newSourceProvider: provider,
      newSourceSecret: '',
      ...RESET_EVENT,
      eventType: startingEventType(state, sources, NEW_SOURCE, provider),
    });
  const loadedPaths = catalog.fieldsReady ? catalog.fields.map((f) => f.path).join('\n') : null;

  // A chat trigger's fields are checked before create, since the backend
  // refuses any other field once a new source may already exist.
  const fieldsFailed = state.eventType !== '' && catalog.error !== null;
  useEffect(() => {
    if (category !== 'chat') return;
    if (loadedPaths !== null)
      patch({ eventFields: loadedPaths.split('\n'), eventFieldsFailed: false });
    else if (fieldsFailed) patch({ eventFieldsFailed: true });
  }, [category, loadedPaths, fieldsFailed, patch]);

  const eventName = category === 'chat' ? chatEventLabel(state.eventType) : state.eventType;

  return (
    <Stack gap="relaxed">
      <TriggerNameField
        value={state.name}
        onChange={(name) => patch({ name })}
        hint={copy.nameHint}
        placeholder={copy.namePlaceholder}
      />

      <Stack gap="cozy">
        <Stack gap="tight">
          <SectionLabel>Deliver to</SectionLabel>
          <Text size="caption" color="subtle">
            {copy.sourceHelp(productName)}
          </Text>
        </Stack>
        <RadioGroup
          value={state.sourceChoice}
          onValueChange={chooseSource}
          aria-label={copy.sourceLabel}
        >
          <Grid cols={2} gap="cozy">
            {sources.map((s) => (
              <RadioCard
                key={s.id}
                value={s.id}
                selected={state.sourceChoice === s.id}
                onSelect={chooseSource}
                icon={definition.icon}
                title={s.name}
                description={sourceDescription(s, integrations)}
              />
            ))}
            {createsSources && (
              <RadioCard
                value={NEW_SOURCE}
                selected={state.sourceChoice === NEW_SOURCE}
                onSelect={chooseSource}
                icon="plus"
                title="New source"
                description="Register a new origin that posts to this endpoint."
              />
            )}
          </Grid>
        </RadioGroup>
        {createsSources
          ? !sources.some((s) => s.provider === 'github') && (
              <Text size="caption" color="subtle">
                GitHub sources come from a GitHub integration. <IntegrationsLink />
              </Text>
            )
          : sources.length === 0 && (
              <Text size="caption" color="subtle">
                Add a Slack integration to use chat commands. <IntegrationsLink />
              </Text>
            )}
        {chosen?.integration ? (
          <IntegrationNote
            integration={chosen.integration}
            provider={chosen.provider}
            displayName={integrations.get(chosen.integration)?.displayName}
          />
        ) : (
          // A source that does not exist yet has no request URL to show.
          chosen !== undefined && (
            <Text size="micro" mono color="subtle" truncate>
              {endpointFor(ingestHost, chosen.id)}
            </Text>
          )
        )}
      </Stack>

      {state.sourceChoice === NEW_SOURCE && (
        <Stack gap="cozy">
          <FormField
            label="Source name"
            id="wizard-source-name"
            hint="How this origin appears in the sources list, e.g. prod-alertmanager."
            required
          >
            <Input
              id="wizard-source-name"
              value={state.newSourceName}
              onChange={(e) => patch({ newSourceName: e.target.value })}
              placeholder="prod-alertmanager"
              maxLength={128}
            />
          </FormField>
          <Stack gap="snug">
            <SectionLabel>Provider</SectionLabel>
            <RadioGroup
              value={state.newSourceProvider}
              onValueChange={chooseProvider}
              aria-label="Provider"
            >
              <Grid cols={2} gap="cozy">
                {NEW_SOURCE_PROVIDERS.map((p) => (
                  <RadioCard
                    key={p.id}
                    value={p.id}
                    selected={state.newSourceProvider === p.id}
                    onSelect={chooseProvider}
                    icon={p.icon}
                    title={p.name}
                    description={p.description}
                  />
                ))}
              </Grid>
            </RadioGroup>
          </Stack>
          {state.newSourceProvider === GENERIC_PROVIDER && (
            <GenericSourceSetup
              draft={state.newSourceGeneric}
              onChange={(next) =>
                patch({
                  newSourceGeneric: next,
                  ...(next.eventLocation !== state.newSourceGeneric.eventLocation && {
                    eventType: defaultEventType(next.eventLocation),
                  }),
                })
              }
              secret={state.newSourceSecret}
              onSecretChange={(newSourceSecret) => patch({ newSourceSecret })}
            />
          )}
        </Stack>
      )}

      <EventFiltersSection
        title="Event filters"
        category={category}
        catalog={catalog}
        eventType={state.eventType}
        filters={state.filters}
        schemaless={schemaless}
        eventHelp={
          category === 'chat'
            ? 'The message that starts a run. Messages from bots and apps never do.'
            : schemaless
              ? 'The event type this trigger listens for, as the sender names it. Types this source has received are suggested.'
              : "The event type this trigger listens for, from the provider's published schema."
        }
        filtersHelp={copy.filtersHelp}
        onEventTypeChange={(eventType) => {
          if (category === 'chat') {
            // Picking the chosen event again keeps its loaded fields.
            if (eventType === state.eventType) return;
            patch({ eventType, eventFields: null, eventFieldsFailed: false, filters: [] });
          } else {
            // Typing keeps the filters: a schemaless source's fields do not depend on the event.
            patch(schemaless ? { eventType } : { eventType, filters: [] });
          }
        }}
        onFiltersChange={(filters) => patch({ filters })}
      />

      <SenderRestrictionEditor
        identifiesSenders={catalog.identifiesSenders}
        roles={catalog.roles}
        value={state.senders}
        onChange={(senders) => patch({ senders })}
        idPlaceholder={SENDER_ID_EXAMPLE[category]}
      />

      <PromptField
        value={state.promptTemplate}
        onChange={(next) => patch({ promptTemplate: next })}
        hint="What the run starts with. Delivery values follow it in a block marked as untrusted data."
        catalog={fields}
        catalogLabel={
          schemaless
            ? 'Delivery metadata. Type any payload path, such as {{ data.issue.title }}.'
            : state.eventType
              ? `Fields on ${eventName} ${copy.arrivals}.`
              : 'Choose an event to see its fields.'
        }
        placeholder={schemaless ? GENERIC_PROMPT_PLACEHOLDER : copy.promptPlaceholder}
      />
      <DataBlockPreview template={state.promptTemplate} />
    </Stack>
  );
}

function validateSource(category: SourceCategory) {
  return (state: WizardState) =>
    validateNamedPromptStep(state, (s) => {
      if (s.sourceChoice === NEW_SOURCE) {
        if (!s.newSourceName.trim())
          return { valid: false, hint: 'Name the source you are creating.' };
        if (!s.newSourceProvider) return { valid: false, hint: 'Choose a provider.' };
        if (s.newSourceProvider === GENERIC_PROVIDER) {
          const hint = genericDraftHint(s.newSourceGeneric, s.newSourceSecret);
          if (hint !== undefined) return { valid: false, hint };
        }
      } else if (!s.sourceChoice) {
        return { valid: false, hint: `Choose where ${COPY[category].arrivals} come from.` };
      }
      if (!s.eventType.trim())
        return {
          valid: false,
          hint:
            category === 'chat'
              ? 'Choose the message this trigger listens for.'
              : 'Choose the event this trigger listens for.',
        };
      const filters = validateFilters(s.filters);
      if (!filters.valid || category !== 'chat') return filters;
      return validateChatFields(s);
    });
}

/**
 * Every field a chat trigger names on its source step: prompt placeholders
 * and filter fields. The backend refuses anything else at create.
 */
function validateChatFields(s: WizardState) {
  if (s.eventFields === null)
    return {
      valid: false,
      hint: s.eventFieldsFailed
        ? 'Could not load the message fields. Close the wizard and open it again to retry.'
        : 'Loading the message fields…',
    };
  const keys = [
    ...placeholderKeys(s.promptTemplate),
    ...s.filters.map((row) => row.field.trim()).filter(Boolean),
  ];
  const unknown = firstUnknownChatField(keys, s.eventFields);
  return unknown === undefined ? VALID : { valid: false, hint: unknownFieldHint(unknown) };
}

/** The Integration that owns the chosen source, if one does. */
function owningIntegration(state: WizardState, context: WizardContext) {
  if (state.sourceChoice === NEW_SOURCE) return undefined;
  const source = context.sources.find((s) => s.id === state.sourceChoice);
  return source?.integration ? { name: source.integration, provider: source.provider } : undefined;
}

/** The done block of a trigger on an Integration's source: there is nothing to set up. */
function IntegrationDone({
  name,
  provider,
  chat,
}: {
  name: string;
  provider: string;
  chat: boolean;
}) {
  const displayName = useIntegrationSummaries().get(name)?.displayName;
  return (
    <Stack gap="snug" minWidth="prose" maxWidth="prose" align="center">
      <IntegrationNote integration={name} provider={provider} displayName={displayName} />
      {chat && (
        <Text size="caption" color="subtle" align="center">
          Invite the bot to the channels this trigger should hear.
        </Text>
      )}
    </Stack>
  );
}

/** The chat command kind's done block: the request URL the chat app sends events to. */
function ChatDoneContent({ state, context, endpoint }: DoneContentProps) {
  const owner = owningIntegration(state, context);
  if (owner) return <IntegrationDone name={owner.name} provider={owner.provider} chat />;
  if (!endpoint) return null;
  const provider = catalogProvider(state, context.sources);
  const note = `Set this request URL in your ${providerName(provider)} app’s event settings.`;
  return (
    <Stack gap="snug" minWidth="prose" maxWidth="prose">
      <FieldRow
        leading={
          <Text as="span" size="caption" mono color="subtle">
            request URL
          </Text>
        }
        actions={<CopyButton value={endpoint} label="Copy request URL" />}
      >
        <Text as="span" size="caption" mono truncate>
          {endpoint}
        </Text>
      </FieldRow>
      <Text size="caption" color="subtle" align="center">
        {note}
      </Text>
    </Stack>
  );
}

function WebhookDoneContent({ state, context, endpoint, secret }: DoneContentProps) {
  const owner = owningIntegration(state, context);
  if (owner) return <IntegrationDone name={owner.name} provider={owner.provider} chat={false} />;
  if (!endpoint) return null;
  const pasted =
    state.sourceChoice === NEW_SOURCE &&
    state.newSourceProvider === GENERIC_PROVIDER &&
    pastesSecret(state.newSourceGeneric);
  return (
    <Stack gap="snug" minWidth="prose" maxWidth="prose">
      <FieldRow
        leading={<Icon name="lock" size="2xs" color="status-healthy" label="" />}
        actions={<CopyButton value={endpoint} label="Copy webhook URL" />}
      >
        <Text as="span" size="caption" mono truncate>
          {endpoint}
        </Text>
      </FieldRow>
      <FieldRow
        leading={
          <Text as="span" size="caption" mono color="subtle">
            content type
          </Text>
        }
        actions={<CopyButton value="application/json" label="Copy content type" />}
      >
        <Text as="span" size="caption" mono color="muted" truncate>
          application/json
        </Text>
      </FieldRow>
      {secret ? (
        <>
          <FieldRow
            leading={
              <Text as="span" size="caption" mono color="subtle">
                secret
              </Text>
            }
            actions={<CopyButton value={secret} label="Copy signing secret" />}
          >
            <Text as="span" size="caption" mono color="muted" truncate>
              {secret}
            </Text>
          </FieldRow>
          <Text size="caption" color="subtle" align="center">
            Add this URL, content type and secret to your provider&apos;s webhook settings. The
            secret is shown once.
          </Text>
        </>
      ) : (
        <Text size="caption" color="subtle" align="center">
          {pasted
            ? 'Add this URL and content type to your sender’s webhook settings. Deliveries are verified with the secret you pasted.'
            : `Add this URL and content type to your provider’s webhook settings on ${context.ingestHost}. The signing secret was shown when the source was created.`}
        </Text>
      )}
    </Stack>
  );
}

/** The source step, review rows and draft both kinds share; they differ in their category. */
function sourceKind(
  category: SourceCategory,
): Pick<
  TriggerKindDefinition,
  'apiKind' | 'sourceCategory' | 'steps' | 'summarize' | 'draftPatch'
> {
  return {
    apiKind: 'webhook',
    sourceCategory: category,
    steps: [
      {
        id: 'source',
        railTitle: 'Source',
        railSub: category === 'chat' ? 'Where messages come from' : 'Where it comes from',
        description: (productName) =>
          category === 'chat'
            ? `Choose the chat app that sends messages to ${productName}, which message starts a run, and what the agent is asked to do.`
            : `Choose the source that posts to ${productName}, which of its events starts a run, and what the agent is asked to do.`,
        Component: StepSource,
        validate: validateSource(category),
      },
    ],
    summarize: (state, context) => {
      const source = context.sources.find((s) => s.id === state.sourceChoice);
      const rows = [
        {
          key: 'Source',
          value:
            state.sourceChoice === NEW_SOURCE
              ? `${state.newSourceName || '—'} (new, ${providerName(state.newSourceProvider)})`
              : (source?.name ?? '—'),
        },
        category === 'chat'
          ? { key: 'Event', value: chatEventLabel(state.eventType) }
          : { key: 'Event', value: state.eventType, mono: true },
      ];
      if (state.sourceChoice === NEW_SOURCE && state.newSourceProvider === GENERIC_PROVIDER) {
        const method = VERIFICATION_METHODS.find((m) => m.value === state.newSourceGeneric.method);
        rows.push({
          key: 'Verification',
          value: `${method?.title ?? ''}, ${pastesSecret(state.newSourceGeneric) ? 'pasted secret' : 'generated secret'}`,
        });
      }
      const filters = describeMatchCondition(state.filters);
      if (filters) rows.push({ key: 'Filters', value: filters, mono: true });
      const senders = [...splitIds(state.senders.ids), ...state.senders.roles];
      if (senders.length > 0) rows.push({ key: 'Senders', value: senders.join(', '), mono: true });
      return rows;
    },
    draftPatch: (state) => {
      // The match condition is webhook-only, so it is folded here beside the
      // source and event it belongs to rather than in the shared draft builder.
      const matchCondition = matchConditionFrom(state.filters);
      const matchContains = matchContainsFrom(state.filters);
      const senderRestriction = senderRestrictionFrom(state.senders);
      // Coalescing only works with `wait`, so a leftover value is dropped otherwise.
      const coalesce = state.overflow === 'wait' ? coalesceFrom(coalesceDraftOf(state)) : undefined;
      return {
        source:
          state.sourceChoice !== NEW_SOURCE
            ? { existingId: state.sourceChoice }
            : {
                newName: state.newSourceName.trim(),
                provider: state.newSourceProvider,
                ...(state.newSourceProvider === GENERIC_PROVIDER && {
                  config: genericConfigFrom(state.newSourceGeneric),
                  ...(pastesSecret(state.newSourceGeneric) && {
                    signingSecret: state.newSourceSecret.trim(),
                  }),
                }),
              },
        eventType: state.eventType.trim(),
        ...(matchCondition ? { matchCondition } : {}),
        ...(matchContains ? { matchContains } : {}),
        ...(senderRestriction ? { senderRestriction } : {}),
        ...(coalesce ? { coalesce } : {}),
      };
    },
  };
}

export const webhookKind: TriggerKindDefinition = {
  id: 'webhook',
  icon: 'webhook',
  title: 'Webhook',
  description: (productName) =>
    `An external service posts a signed event to your ${productName} endpoint.`,
  example: 'GitHub, Alertmanager, any signed webhook',
  ...sourceKind('webhook'),
  doneContent: WebhookDoneContent,
};

/**
 * A chat command trigger is stored as a webhook trigger on a chat source, so
 * this entry reuses the webhook module and lists only chat sources.
 */
export const chatKind: TriggerKindDefinition = {
  id: 'chat',
  icon: 'send',
  title: 'Chat command',
  description: 'Someone mentions the bot in a channel or sends it a direct message.',
  example: 'Slack',
  ...sourceKind('chat'),
  doneContent: ChatDoneContent,
  coalesceKeyExample: chatConversationKey,
};
