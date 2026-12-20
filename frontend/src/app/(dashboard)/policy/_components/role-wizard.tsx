'use client';

/** @tier 3 — A role name is fixed once created. */
import { useState } from 'react';
import { FormField, Input, SectionHeading, Wizard } from '@runkora/hades';
import { createRoleAction, upsertRoleAction } from '../_actions/roles';
import type { RoleEntry } from '../_types';
import { AccessWizard, type AccessWizardProps } from './access-wizard';

export const MAX_ROLE_DESCRIPTION_LENGTH = 500;

interface Props extends AccessWizardProps {
  existingRoleNames: string[];
  role?: RoleEntry;
}

export function RoleWizard({ role, existingRoleNames, ...props }: Props) {
  const [roleName, setRoleName] = useState('');
  const name = role?.role ?? roleName.trim();
  const original = role?.description ?? '';
  const [draft, setDraft] = useState(original);
  const description = draft.trim();
  const changed = description !== original;
  const descriptionError = /[\p{Cc}\p{Zl}\p{Zp}]/u.test(description)
    ? 'Keep the description on a single line without control characters.'
    : [...description].length > MAX_ROLE_DESCRIPTION_LENGTH
      ? `Use ${MAX_ROLE_DESCRIPTION_LENGTH} characters or fewer for the description.`
      : undefined;
  const hint = !name
    ? 'Name the role before you continue.'
    : !role && existingRoleNames.includes(name)
      ? `A role named "${name}" already exists. Choose a different name.`
      : undefined;
  return (
    <AccessWizard
      {...props}
      kind="role"
      subject={name}
      initialScopes={role ? (role.scopes ?? []) : undefined}
      firstHint={hint ?? descriptionError}
      detailsChanged={changed}
      resetSubject={() => {
        setRoleName('');
        setDraft('');
      }}
      save={(scopes) =>
        role
          ? upsertRoleAction({
              role: name,
              scopes,
              ...(changed && { description }),
              expected_description: original,
              expected_id: role.id,
              expected_scopes: role.scopes ?? [],
            })
          : createRoleAction({ role: name, scopes, ...(description && { description }) })
      }
      firstStep={
        <SectionHeading
          icon="user-check"
          title="Details"
          description={
            role
              ? 'The role name comes from your identity provider. You can update the description.'
              : 'Use the role name from your identity provider. You can change the description later.'
          }
        >
          <FormField id="role-name" label="Role name" required={!role}>
            <Input
              type="text"
              placeholder="e.g. ml-engineer"
              value={role?.role ?? roleName}
              readOnly={!!role}
              onChange={(e) => setRoleName(e.target.value)}
              autoFocus={!role}
            />
          </FormField>
          <FormField
            id="role-description"
            label="Description"
            hint="Optional. Explain who this role is for or when to assign it."
          >
            <Input
              value={draft}
              autoFocus={!!role}
              aria-invalid={!!descriptionError}
              placeholder="e.g. For the on-call team during incident triage."
              onChange={(e) => setDraft(e.target.value)}
            />
          </FormField>
        </SectionHeading>
      }
      reviewSubject={(onEdit) => (
        <Wizard.ReviewCard
          icon="user-check"
          title="Details"
          onEdit={onEdit}
          rows={[
            { label: 'Role', value: name, mono: true },
            ...(description || original
              ? [{ label: 'Description', value: description || 'Removed' }]
              : []),
          ]}
        />
      )}
    />
  );
}
