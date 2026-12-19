'use client';

/** @tier 3 — settings-scoped. Creates a personal API key or edits its permissions. Creation includes name and expiry,
 * scopes, then review. The success step shows the key once; it cannot be read back afterwards. */

import { useCallback, useState } from 'react';
import {
  Alert,
  Button,
  CopyField,
  FormField,
  Icon,
  Input,
  SectionHeading,
  Stack,
  Text,
  Wizard,
  useWizardSteps,
} from '@runkora/hades';
import { ScopeReview } from '@runkora/components/scope-review';
import { ScopeChipList, ScopePicker } from '@runkora/components';
import type { ScopeOption } from '@runkora/components';
import { hasScopeCovering } from '@runkora/lib/permissions';
import type { CreatePATResponse, PAT } from '@runkora/shared/api';
import { plural } from '@runkora/utils';
import { createToken, updateTokenScopes } from '../_actions/tokens';

interface ApiKeyWizardProps {
  editing?: PAT;
  /** Every scope the key can carry; a key cannot exceed the creator's own access. */
  availableScopes: string[];
  /** The vocabulary entries behind `availableScopes`; the picker groups by them and shows descriptions. */
  scopeOptions?: ScopeOption[];
  onClose: () => void;
  /** Refresh the list after either mutation. */
  onSaved: () => void;
}

const STEPS = [
  { id: 'details', title: 'Details', sub: 'Name the key and set its expiry' },
  { id: 'scopes', title: 'Permissions', sub: 'Choose what it can do' },
  { id: 'review', title: 'Review', sub: 'Check and create the key' },
];

const EDIT_STEPS = [STEPS[1], { id: 'review', title: 'Review', sub: 'Check permission changes' }];

const MAX_NAME = 128;
const MAX_EXPIRY_DAYS = 365;
const DEFAULT_EXPIRY_DAYS = '90';

const fmtLongDate = (iso: string) =>
  new Date(iso).toLocaleDateString(undefined, { year: 'numeric', month: 'long', day: 'numeric' });

/** An empty expiry means the server default; anything else must be a whole number of days in range. */
function expiryProblem(expiresInDays: string): string | null {
  if (expiresInDays.trim() === '') return null;
  const days = Number(expiresInDays);
  if (!Number.isInteger(days) || days < 1 || days > MAX_EXPIRY_DAYS) {
    return `Expiry must be between 1 and ${MAX_EXPIRY_DAYS} days.`;
  }
  return null;
}

export function ApiKeyWizard({
  editing,
  availableScopes,
  scopeOptions,
  onClose,
  onSaved,
}: ApiKeyWizardProps) {
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [created, setCreated] = useState<CreatePATResponse | null>(null);

  const flow = editing ? EDIT_STEPS : STEPS;
  const title = editing ? 'Edit API key permissions' : 'Create API key';
  const original = editing?.scopes ?? [];
  // A narrower scope can still be valid when the account now holds a broader one.
  const retained = original.filter((scope) => hasScopeCovering(availableScopes, scope));
  const additional = retained.filter((scope) => !availableScopes.includes(scope));
  const unavailable = original.filter((scope) => !retained.includes(scope));
  const [name, setName] = useState(editing?.name ?? '');
  const [expiresInDays, setExpiresInDays] = useState(DEFAULT_EXPIRY_DAYS);
  const [scopes, setScopes] = useState<string[]>(retained);
  const removed = original.filter((scope) => !scopes.includes(scope));
  const added = scopes.filter((scope) => !original.includes(scope));

  const trimmedName = name.trim();
  const detailsProblem = !trimmedName
    ? 'Name the key before you continue.'
    : (expiryProblem(expiresInDays) ?? undefined);

  const hints: (string | undefined)[] = [
    ...(editing ? [] : [detailsProblem]),
    scopes.length === 0
      ? 'Choose at least one permission before you continue.'
      : editing && !removed.length && !added.length
        ? 'Change at least one permission to continue.'
        : undefined,
    undefined,
  ];
  const steps = useWizardSteps({
    stepCount: flow.length,
    hints,
    locked: submitting,
    reviewStep: flow.length - 1,
    onNavigate: () => setSubmitError(null),
  });

  const handleSubmit = useCallback(async () => {
    setSubmitting(true);
    setSubmitError(null);
    try {
      if (editing) {
        const result = await updateTokenScopes(editing.id, scopes);
        if (!result.ok) {
          setSubmitError(result.message);
          return;
        }
        onSaved();
        onClose();
        return;
      }
      const result = await createToken({
        name: trimmedName,
        expires_in_days: expiresInDays.trim() === '' ? undefined : Number(expiresInDays),
        scopes,
      });
      if (!result.ok) {
        setSubmitError(result.message);
        return;
      }
      setCreated(result.pat);
      onSaved();
    } catch {
      // A transport failure reaches here instead of a result; the wizard stays open to retry.
      setSubmitError(
        editing
          ? 'Could not update permissions. Check your connection and try again.'
          : 'Could not create the key. Check your connection and try again.',
      );
    } finally {
      setSubmitting(false);
    }
  }, [trimmedName, expiresInDays, scopes, onSaved, editing, onClose]);

  const createAnother = () => {
    steps.reset();
    setName('');
    setExpiresInDays(DEFAULT_EXPIRY_DAYS);
    setScopes([]);
    setSubmitError(null);
    setCreated(null);
  };

  const expiryLabel =
    expiresInDays.trim() === '' ? 'Server default' : plural(Number(expiresInDays), 'day', 'days');

  const body = (() => {
    switch (flow[steps.step].id) {
      case 'details':
        return (
          <SectionHeading
            icon="key"
            title="Details"
            description="Name the tool or device that will use this key and choose when access ends."
          >
            <FormField
              id="api-key-name"
              label="Name"
              required
              hint={`A short label to identify this key. Max ${MAX_NAME} characters.`}
            >
              <Input
                type="text"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="e.g. Laptop CLI"
                maxLength={MAX_NAME}
                autoFocus
              />
            </FormField>
            <FormField
              id="api-key-expiry"
              label="Expires in (days)"
              hint={`Defaults to ${DEFAULT_EXPIRY_DAYS} days. Maximum ${MAX_EXPIRY_DAYS} days.`}
            >
              <Input
                type="number"
                value={expiresInDays}
                onChange={(e) => setExpiresInDays(e.target.value)}
                min={1}
                max={MAX_EXPIRY_DAYS}
                placeholder={DEFAULT_EXPIRY_DAYS}
              />
            </FormField>
          </SectionHeading>
        );
      case 'scopes':
        return (
          <SectionHeading
            icon="shield-check"
            title="Permissions"
            description={
              editing
                ? 'Choose what ' +
                  editing.name +
                  ' can do. Changes apply to every tool using this key.'
                : 'Select only the permissions this tool needs. You can grant permissions you have yourself.'
            }
          >
            {unavailable.length > 0 && (
              <Alert variant="warning">
                <Stack gap="snug">
                  You can no longer grant these permissions. Saving will remove them from this key.
                  <ScopeChipList scopes={unavailable} />
                </Stack>
              </Alert>
            )}
            {availableScopes.length === 0 ? (
              <Text size="supporting" color="muted">
                No scopes available. Your account has no granted permissions.
              </Text>
            ) : (
              <ScopePicker
                options={
                  additional.length && scopeOptions
                    ? [...scopeOptions, ...additional.map((scope) => ({ scope }))]
                    : scopeOptions
                }
                scopes={[...availableScopes, ...additional]}
                selected={scopes}
                onChange={setScopes}
              />
            )}
          </SectionHeading>
        );
      default:
        return (
          <SectionHeading
            icon="rocket"
            title="Review"
            description={
              editing
                ? 'Review the changes to ' + editing.name + '. The key and expiry stay the same.'
                : 'Check the details below, then create the key.'
            }
          >
            {submitError && <Alert variant="error">{submitError}</Alert>}
            <Wizard.ReviewStep>
              <Wizard.ReviewCard
                icon="key"
                title="Details"
                onEdit={editing ? undefined : () => steps.goTo(0)}
                rows={[
                  { label: 'Name', value: trimmedName || 'Not set' },
                  editing
                    ? {
                        label: 'Expires',
                        value: editing.expires_at
                          ? fmtLongDate(editing.expires_at)
                          : 'Never expires',
                      }
                    : { label: 'Expires in', value: expiryLabel },
                ]}
              />
              <Wizard.ReviewCard
                icon="shield-check"
                title="Permissions"
                onEdit={() => steps.goTo(flow.length - 2)}
                rows={[{ label: 'Selected', value: plural(scopes.length, 'scope', 'scopes') }]}
              >
                <ScopeReview scopes={scopes} editing={!!editing} added={added} removed={removed} />
              </Wizard.ReviewCard>
            </Wizard.ReviewStep>
          </SectionHeading>
        );
    }
  })();

  return (
    <Wizard
      open
      // The key is shown once, on the success step. Only its buttons close it, so an
      // outside click cannot discard a key the user has not copied.
      onClose={submitting || created ? () => undefined : onClose}
      icon="key"
      title={title}
      hint={created ? undefined : steps.hint}
      rail={
        <Wizard.Rail
          label={title}
          steps={flow}
          current={steps.step}
          maxVisited={steps.maxVisited}
          onGoTo={steps.goTo}
        />
      }
      footer={
        <Wizard.Footer
          step={steps.step}
          totalSteps={flow.length}
          onBack={steps.isFirst ? undefined : steps.back}
          onNext={steps.next}
          nextDisabled={steps.nextDisabled}
          onSubmit={steps.isLast ? () => void handleSubmit() : undefined}
          submitLabel={editing ? 'Save permissions' : 'Create key'}
          pending={submitting}
        />
      }
    >
      {created ? (
        <Wizard.Success
          title="API key created"
          description={created.name}
          actions={
            <>
              <Button variant="secondary" onClick={createAnother}>
                Create another
                <Icon name="plus" />
              </Button>
              <Button onClick={onClose}>Done, I&apos;ve copied it</Button>
            </>
          }
        >
          {/* The token is a ~1,000 character JWT. Without a bound, its unbreakable text sets the
              width of this centred column instead of truncating inside the copy field. */}
          <Stack gap="cozy" maxWidth={{ base: 'full', sm: 'document' }}>
            <Alert variant="warning">
              <Icon name="triangle-alert" color="status-degraded" />
              <Stack gap="tight">
                <Text size="supporting" color="foreground" weight="heavy">
                  Copy this key now.
                </Text>
                <Text size="supporting" color="foreground">
                  It will not be shown again. If you lose it, you will need to revoke it and create
                  a new one.
                </Text>
              </Stack>
            </Alert>
            <Stack gap="tight">
              <Text size="caption" color="subtle" weight="emphasis">
                Your API key
              </Text>
              <CopyField
                key={created.token}
                value={created.token}
                ariaLabel="Copy API key to clipboard"
                mono
              />
              <Text size="caption" color="subtle">
                {created.expires_at
                  ? `Expires ${fmtLongDate(created.expires_at)}`
                  : 'Never expires'}
              </Text>
            </Stack>
          </Stack>
        </Wizard.Success>
      ) : (
        <Stack
          grow
          overflowY="auto"
          padding="comfortable"
          gap="relaxed"
          style={{ overflowWrap: 'anywhere' }}
        >
          {body}
        </Stack>
      )}
    </Wizard>
  );
}
