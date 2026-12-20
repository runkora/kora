'use client';

/** @tier 3 — policy-scoped. Creates a role: name, scopes, then review. Editing
 * an existing role stays in the roles tab's edit modal. */

import { useCallback, useState } from 'react';
import {
  Alert,
  Button,
  FormField,
  Icon,
  Input,
  SectionHeading,
  Stack,
  Text,
  Wizard,
  useWizardSteps,
} from '@runkora/hades';
import { ScopeChipList, ScopePicker } from '@runkora/components';
import type { ScopeOption } from '@runkora/components';
import { plural } from '@runkora/utils';
import { createRoleAction } from '../_actions/roles';

interface CreateRoleWizardProps {
  /** Every scope the role can carry. */
  availableScopes: string[];
  /** The vocabulary entries behind `availableScopes`; the picker groups by them and shows descriptions. */
  scopeOptions?: ScopeOption[];
  /** Set when the scope vocabulary failed to load; scopes cannot be chosen without it. */
  scopesError?: string | null;
  /** Names already in use, for early feedback. The create action checks the name again before saving. */
  existingRoleNames: string[];
  onClose: () => void;
  /** Called once the role exists, so the list can refresh behind the success screen. */
  onCreated: () => void;
}

const STEPS = [
  { id: 'name', title: 'Name', sub: 'Name the role' },
  { id: 'scopes', title: 'Scopes', sub: 'Choose what it grants' },
  { id: 'review', title: 'Review', sub: 'Check and create the role' },
];

const NAME = 0;
const SCOPES = 1;
const REVIEW = 2;

export function CreateRoleWizard({
  availableScopes,
  scopeOptions,
  scopesError = null,
  existingRoleNames,
  onClose,
  onCreated,
}: CreateRoleWizardProps) {
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [created, setCreated] = useState(false);

  const [roleName, setRoleName] = useState('');
  const [scopes, setScopes] = useState<string[]>([]);
  const name = roleName.trim();
  // Role names are case-sensitive in the policy service, so `Engineer` is not `engineer`.
  const nameTaken = existingRoleNames.includes(name);

  const nameHint = !name
    ? 'Name the role before you continue.'
    : nameTaken
      ? `A role named "${name}" already exists. Choose a different name.`
      : undefined;

  const hints: (string | undefined)[] = [
    nameHint,
    scopes.length === 0 ? 'Choose at least one scope before you continue.' : undefined,
    undefined,
  ];
  const steps = useWizardSteps({
    stepCount: STEPS.length,
    hints,
    locked: submitting,
    reviewStep: REVIEW,
    onNavigate: () => setSubmitError(null),
  });

  const handleSubmit = useCallback(async () => {
    setSubmitting(true);
    setSubmitError(null);
    try {
      const result = await createRoleAction({ role: name, scopes });
      if (!result.ok) {
        setSubmitError(result.message);
        return;
      }
      setCreated(true);
      onCreated();
    } catch {
      // A transport failure reaches here instead of a result; the wizard stays open to retry.
      setSubmitError('Could not create the role. Check your connection and try again.');
    } finally {
      setSubmitting(false);
    }
  }, [name, scopes, onCreated]);

  const createAnother = () => {
    steps.reset();
    setRoleName('');
    setScopes([]);
    setSubmitError(null);
    setCreated(false);
  };

  const body = (() => {
    switch (steps.step) {
      case NAME:
        return (
          <SectionHeading
            icon="user-check"
            title="Name"
            description="The role name as it appears in the OIDC role claim. It cannot be changed after the role is created."
          >
            <FormField id="role-name" label="Role name" required>
              <Input
                type="text"
                placeholder="e.g. ml-engineer"
                value={roleName}
                onChange={(e) => setRoleName(e.target.value)}
                autoFocus
              />
            </FormField>
          </SectionHeading>
        );
      case SCOPES:
        return (
          <SectionHeading
            icon="shield-check"
            title="Scopes"
            description="Choose what members of this role are allowed to do."
          >
            {scopesError ? (
              <Alert variant="error">{scopesError}</Alert>
            ) : (
              <ScopePicker
                options={scopeOptions}
                scopes={availableScopes}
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
            description="Check the details below, then create the role."
          >
            {submitError && <Alert variant="error">{submitError}</Alert>}
            <Wizard.ReviewStep>
              <Wizard.ReviewCard
                icon="user-check"
                title="Name"
                onEdit={() => steps.goTo(NAME)}
                rows={[{ label: 'Role', value: name || 'Not set', mono: name.length > 0 }]}
              />
              <Wizard.ReviewCard
                icon="shield-check"
                title="Scopes"
                onEdit={() => steps.goTo(SCOPES)}
                rows={[{ label: 'Selected', value: plural(scopes.length, 'scope', 'scopes') }]}
              >
                <Stack paddingBlock="snug">
                  <ScopeChipList scopes={scopes} max={8} />
                </Stack>
              </Wizard.ReviewCard>
            </Wizard.ReviewStep>
          </SectionHeading>
        );
    }
  })();

  return (
    <Wizard
      open
      onClose={submitting ? () => undefined : onClose}
      icon="user-check"
      title="Create role"
      hint={created ? undefined : steps.hint}
      rail={
        <Wizard.Rail
          label="Create role"
          steps={STEPS}
          current={steps.step}
          maxVisited={steps.maxVisited}
          onGoTo={steps.goTo}
        />
      }
      footer={
        <Wizard.Footer
          step={steps.step}
          totalSteps={STEPS.length}
          onBack={steps.isFirst ? undefined : steps.back}
          onNext={steps.next}
          nextDisabled={steps.nextDisabled}
          onSubmit={steps.isLast ? () => void handleSubmit() : undefined}
          submitLabel="Create role"
          pending={submitting}
        />
      }
    >
      {created ? (
        <Wizard.Success
          title="Role created"
          description={
            <>
              <Text as="span" size="supporting" weight="heavy" mono>
                {name}
              </Text>{' '}
              now grants {plural(scopes.length, 'scope', 'scopes')}.
            </>
          }
          actions={
            <>
              <Button variant="secondary" onClick={onClose}>
                Done
              </Button>
              <Button onClick={createAnother}>
                Create another
                <Icon name="plus" />
              </Button>
            </>
          }
        />
      ) : (
        <Stack grow overflowY="auto" padding="loose" gap="relaxed">
          {body}
        </Stack>
      )}
    </Wizard>
  );
}
