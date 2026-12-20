'use client';

/** @tier 3 — Shared selection and review for direct grants and roles. */
import { useMemo, useState, type ReactNode } from 'react';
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
import { ScopeChipList } from '@runkora/components/scope-chip-list';
import { AccessReview } from '@runkora/components/permissions/permission-summary';
import { PermissionComposer } from '@runkora/components/permissions/permission-composer';
import {
  permissionGroups,
  coveringScope,
  resolvePermissions,
  type IntegrationInfo,
} from '@runkora/components/permissions/permission-model';
import type { ScopeOption } from '@runkora/components/scope-option';
import { plural } from '@runkora/utils';

export interface AccessWizardProps {
  availableScopes: string[];
  viewerScopes?: string[];
  integrations?: IntegrationInfo[];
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
  detailsChanged?: boolean;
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
  detailsChanged,
  reviewSubject,
  resetSubject,
  availableScopes,
  scopeOptions,
  integrations,
  viewerScopes,
  scopesError,
  save,
  onClose,
  onSaved,
}: Props) {
  const editing = initialScopes !== undefined;
  const grant = kind === 'grant';
  const editingGrant = editing && grant;
  const title = (editing ? 'Edit ' : 'Create ') + kind;
  const [history, setHistory] = useState<string[][]>(() => [[...new Set(initialScopes)]]);
  const scopes = history[history.length - 1];
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);

  const added = scopes.filter((scope) => !initialScopes?.includes(scope));
  const removed = [...new Set(initialScopes)].filter((scope) => !scopes.includes(scope));
  const scopesChanged = added.length > 0 || removed.length > 0;
  const canAssign = useMemo(() => {
    const held = viewerScopes && new Set(viewerScopes);
    return (scope: string) => !held || held.has(scope) || !!coveringScope(scope, held);
  }, [viewerScopes]);
  const outside = scopes.filter((s) => !canAssign(s));
  // Policy may have pruned the last scope when a model was deleted.
  const keepEmpty = !grant && editing && !initialScopes.length && detailsChanged;
  const scopeHint = outside.length
    ? !grant && editing && detailsChanged && !scopesChanged
      ? 'Saving a description checks every permission on the role. Ask an administrator who holds them all to update it.'
      : 'You can only assign permissions you hold. Remove the unavailable selections or ask another administrator.'
    : !scopes.length && !keepEmpty
      ? 'Choose at least one permission before you continue.'
      : editing && !detailsChanged && !scopesChanged
        ? grant
          ? 'Change at least one permission to continue.'
          : 'Change the description or permissions to continue.'
        : undefined;
  const rail = [
    ...(editingGrant
      ? []
      : [
          grant
            ? { id: 'user', title: 'Person', sub: 'Choose who the grant is for' }
            : {
                id: 'details',
                title: 'Details',
                sub: editing ? 'Describe the role' : 'Name and describe the role',
              },
        ]),
    {
      id: 'scopes',
      title: 'Permissions',
      sub: grant ? 'Choose what they can do' : 'Choose what it grants',
    },
    {
      id: 'review',
      title: 'Review',
      sub: editing ? 'Check and save changes' : 'Check and create the ' + kind,
    },
  ];
  const scopeStep = editingGrant ? 0 : 1;
  const steps = useWizardSteps({
    stepCount: rail.length,
    hints: [...(editingGrant ? [] : [firstHint]), scopeHint, undefined],
    locked: submitting,
    reviewStep: scopeStep + 1,
    onNavigate: () => setError(null),
  });

  // Keep qualified scopes visible even when only their base scope is in the vocabulary.
  const options = useMemo(() => {
    const vocabulary: ScopeOption[] = scopesError
      ? []
      : scopeOptions?.length
        ? scopeOptions
        : availableScopes.map((scope) => ({ scope }));
    const known = new Set(vocabulary.map((o) => o.scope));
    const extra = initialScopes?.filter((scope) => !known.has(scope)) ?? [];
    return [...vocabulary, ...extra.map((scope) => ({ scope }))];
  }, [availableScopes, initialScopes, scopeOptions, scopesError]);
  const access = useMemo(
    () => resolvePermissions(options, scopes, canAssign),
    [options, scopes, canAssign],
  );
  const groups = useMemo(() => permissionGroups(options, integrations), [options, integrations]);
  const known = new Set(options.map((o) => o.scope));
  const missing = access.all.filter((scope) => !known.has(scope));
  const reviewGroups = missing.length
    ? permissionGroups([...options, ...missing.map((scope) => ({ scope }))], integrations)
    : groups;

  async function submit() {
    setSubmitting(true);
    setError(null);
    try {
      // A description-only edit keeps the original scope order and any repeated entries.
      const result = await save(editing && !scopesChanged ? initialScopes : scopes);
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
    setHistory([[]]);
    setError(null);
    setSaved(false);
  }

  const count = plural(scopes.length, 'selected permission', 'selected permissions');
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
          placement="header"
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
          submitLabel={editingGrant ? 'Save permissions' : editing ? 'Save changes' : title}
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
      ) : steps.step === scopeStep ? (
        <>
          {scopesError && (
            <Alert variant={editing ? 'warning' : 'error'}>
              {scopesError}
              {editing &&
                ` Only the ${kind}'s current scopes are listed. Required access may be missing from the preview.`}
            </Alert>
          )}
          {outside.length > 0 && (
            <Alert variant="warning">
              <ScopeChipList scopes={outside} maxRows={1} />
            </Alert>
          )}
          {groups.length ? (
            <PermissionComposer
              kind={kind}
              subject={subject}
              detail={grant ? 'Direct grant' : 'Role mapping'}
              canAssign={canAssign}
              options={options}
              groups={groups}
              access={access}
              selected={scopes}
              apply={(next) => setHistory((h) => [...h.slice(-20), next])}
              undo={history.length > 1 ? () => setHistory((h) => h.slice(0, -1)) : undefined}
            />
          ) : (
            !scopesError && (
              <Text size="supporting" color="muted">
                No permissions available.
              </Text>
            )
          )}
        </>
      ) : (
        <Stack
          grow
          overflowY="auto"
          padding="comfortable"
          gap="relaxed"
          style={{
            overflowWrap: 'anywhere',
            width: '100%',
            maxWidth: '50rem',
            marginInline: 'auto',
          }}
        >
          {steps.step < scopeStep ? (
            firstStep
          ) : (
            <SectionHeading
              icon="rocket"
              title="Review"
              description={
                editing
                  ? grant
                    ? 'Check the permission changes before saving.'
                    : 'Check the changes before saving.'
                  : `Check the details below, then create the ${kind}.`
              }
            >
              {error && <Alert variant="error">{error}</Alert>}
              {scopesError && (
                <Alert variant="warning">
                  Required access may be missing because the scope vocabulary is unavailable.
                </Alert>
              )}
              <Wizard.ReviewStep>
                {reviewSubject(editingGrant ? undefined : () => steps.goTo(0))}
                <Wizard.ReviewCard
                  icon="shield-check"
                  title="Permissions"
                  onEdit={() => steps.goTo(scopeStep)}
                >
                  <AccessReview
                    groups={reviewGroups}
                    access={access}
                    selected={scopes}
                    changes={editing && scopesChanged ? { added, removed } : undefined}
                  />
                </Wizard.ReviewCard>
              </Wizard.ReviewStep>
            </SectionHeading>
          )}
        </Stack>
      )}
    </Wizard>
  );
}
