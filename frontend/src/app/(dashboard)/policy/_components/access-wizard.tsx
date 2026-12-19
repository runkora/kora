'use client';

/** @tier 3 — Shared selection and review for direct grants and roles. */
import { useState, type ReactNode } from 'react';
import {
  Alert,
  Button,
  Icon,
  SectionHeading,
  Stack,
  Text,
  Wizard,
  useWizardSteps,
} from '@runkora/hades';
import { ScopeChipList, ScopePicker, type ScopeOption } from '@runkora/components';
import { plural } from '@runkora/utils';

export interface AccessWizardProps {
  availableScopes: string[];
  scopeOptions?: ScopeOption[];
  scopesError?: string | null;
  onClose: () => void;
  onSaved: () => void;
}

interface Props extends AccessWizardProps {
  kind: 'grant' | 'role';
  subject: string;
  initialScopes?: string[];
  firstStep: ReactNode;
  firstHint?: string;
  reviewSubject: (onEdit?: () => void) => ReactNode;
  resetSubject: () => void;
  save: (scopes: string[]) => Promise<{ ok: true } | { ok: false; message: string }>;
}

export function AccessWizard({
  kind,
  subject,
  initialScopes,
  firstStep,
  firstHint,
  reviewSubject,
  resetSubject,
  availableScopes,
  scopeOptions,
  scopesError,
  save,
  onClose,
  onSaved,
}: Props) {
  const editing = initialScopes !== undefined;
  const grant = kind === 'grant';
  const title = (editing ? 'Edit ' : 'Create ') + kind;
  const [scopes, setScopes] = useState<string[]>(initialScopes ?? []);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);

  const added = scopes.filter((scope) => !initialScopes?.includes(scope));
  const removed = initialScopes?.filter((scope) => !scopes.includes(scope)) ?? [];
  const scopeHint = !scopes.length
    ? 'Choose at least one scope before you continue.'
    : editing && !added.length && !removed.length
      ? 'Add or remove a scope to continue.'
      : undefined;
  const rail = [
    ...(editing
      ? []
      : [
          grant
            ? { id: 'user', title: 'User', sub: 'Choose who the grant is for' }
            : { id: 'name', title: 'Name', sub: 'Name the role' },
        ]),
    {
      id: 'scopes',
      title: 'Scopes',
      sub: grant ? 'Choose what they can do' : 'Choose what it grants',
    },
    {
      id: 'review',
      title: 'Review',
      sub: editing ? 'Check and save changes' : 'Check and create the ' + kind,
    },
  ];
  const scopeStep = editing ? 0 : 1;
  const steps = useWizardSteps({
    stepCount: rail.length,
    hints: [...(editing ? [] : [firstHint]), scopeHint, undefined],
    locked: submitting,
    reviewStep: scopeStep + 1,
    onNavigate: () => setError(null),
  });

  // Keep qualified scopes visible even when only their base scope is in the vocabulary.
  const options = scopesError
    ? []
    : scopeOptions?.length
      ? scopeOptions
      : availableScopes.map((scope) => ({ scope }));
  const known = new Set(options.map((option) => option.scope));
  const extra = initialScopes?.filter((scope) => !known.has(scope)) ?? [];

  async function submit() {
    setSubmitting(true);
    setError(null);
    try {
      const result = await save(scopes);
      if (!result.ok) {
        setError(result.message);
        return;
      }
      setSaved(true);
      onSaved();
    } catch {
      setError(
        `Could not ${editing ? 'update' : 'create'} the ${kind}. Check your connection and try again.`,
      );
    } finally {
      setSubmitting(false);
    }
  }

  function reset() {
    steps.reset();
    resetSubject();
    setScopes([]);
    setError(null);
    setSaved(false);
  }

  const count = plural(scopes.length, 'scope', 'scopes');
  return (
    <Wizard
      open
      onClose={submitting ? () => undefined : onClose}
      icon={grant ? 'shield-check' : 'user-check'}
      title={editing ? `${title} · ${subject}` : title}
      hint={saved ? undefined : steps.hint}
      rail={
        <Wizard.Rail
          label={title}
          steps={rail}
          current={steps.step}
          maxVisited={steps.maxVisited}
          onGoTo={steps.goTo}
        />
      }
      footer={
        <Wizard.Footer
          step={steps.step}
          totalSteps={rail.length}
          onBack={steps.isFirst ? undefined : steps.back}
          onNext={steps.next}
          nextDisabled={steps.nextDisabled}
          onSubmit={steps.isLast ? () => void submit() : undefined}
          submitLabel={editing ? 'Save' : title}
          pendingLabel={editing ? 'Saving…' : 'Creating…'}
          pending={submitting}
        />
      }
    >
      {saved ? (
        <Wizard.Success
          title={`${grant ? 'Grant' : 'Role'} ${editing ? 'updated' : 'created'}`}
          description={
            <>
              <Text as="span" size="supporting" weight="heavy" mono={!grant}>
                {subject}
              </Text>
              {grant ? ` has ${count} through this grant.` : ` now grants ${count}.`}
            </>
          }
          actions={
            <>
              <Button variant="secondary" onClick={onClose}>
                Done
              </Button>
              {!editing && (
                <Button onClick={reset}>
                  Create another
                  <Icon name="plus" />
                </Button>
              )}
            </>
          }
        />
      ) : (
        <Stack grow overflowY="auto" padding="relaxed" gap="relaxed">
          {steps.step < scopeStep ? (
            firstStep
          ) : steps.step === scopeStep ? (
            <SectionHeading
              icon="shield-check"
              title="Scopes"
              description={
                grant
                  ? 'Choose what this user is allowed to do.'
                  : 'Choose what members of this role are allowed to do.'
              }
            >
              {scopesError && !editing ? (
                <Alert variant="error">{scopesError}</Alert>
              ) : (
                <>
                  {scopesError && (
                    <Text size="caption" color="subtle">
                      {scopesError} Only the {kind}&apos;s current scopes are listed.
                    </Text>
                  )}
                  <ScopePicker
                    options={[...options, ...extra.map((scope) => ({ scope }))]}
                    selected={scopes}
                    onChange={setScopes}
                  />
                </>
              )}
            </SectionHeading>
          ) : (
            <SectionHeading
              icon="rocket"
              title="Review"
              description={
                editing
                  ? 'Check the scope changes before saving.'
                  : `Check the details below, then create the ${kind}.`
              }
            >
              {error && <Alert variant="error">{error}</Alert>}
              <Wizard.ReviewStep>
                {reviewSubject(editing ? undefined : () => steps.goTo(0))}
                <Wizard.ReviewCard
                  icon="shield-check"
                  title="Scopes"
                  onEdit={() => steps.goTo(scopeStep)}
                  rows={[{ label: 'Selected', value: count }]}
                >
                  <Stack paddingBlock="snug" gap="snug">
                    {editing && added.length > 0 && (
                      <>
                        <Text size="caption" weight="emphasis">
                          Added
                        </Text>
                        <ScopeChipList scopes={added} max={8} />
                      </>
                    )}
                    {removed.length > 0 && (
                      <>
                        <Text size="caption" weight="emphasis">
                          Removed
                        </Text>
                        <ScopeChipList scopes={removed} max={8} />
                      </>
                    )}
                    {editing && (
                      <Text size="caption" weight="emphasis">
                        After saving
                      </Text>
                    )}
                    <ScopeChipList scopes={scopes} max={8} />
                  </Stack>
                </Wizard.ReviewCard>
              </Wizard.ReviewStep>
            </SectionHeading>
          )}
        </Stack>
      )}
    </Wizard>
  );
}
