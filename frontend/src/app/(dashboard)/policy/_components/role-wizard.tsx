'use client';

/** @tier 3 — A role name is fixed once created. */
import { useState } from 'react';
import { FormField, Input, SectionHeading, Wizard } from '@runkora/hades';
import { createRoleAction, upsertRoleAction } from '../_actions/roles';
import type { RoleEntry } from '../_types';
import { AccessWizard, type AccessWizardProps } from './access-wizard';

interface Props extends AccessWizardProps {
  existingRoleNames: string[];
  role?: RoleEntry;
}

export function RoleWizard({ role, existingRoleNames, ...props }: Props) {
  const [roleName, setRoleName] = useState('');
  const name = role?.role ?? roleName.trim();
  const hint = !name
    ? 'Name the role before you continue.'
    : existingRoleNames.includes(name)
      ? `A role named "${name}" already exists. Choose a different name.`
      : undefined;
  return (
    <AccessWizard
      {...props}
      kind="role"
      subject={name}
      initialScopes={role ? (role.scopes ?? []) : undefined}
      firstHint={hint}
      resetSubject={() => setRoleName('')}
      save={(scopes) =>
        role
          ? upsertRoleAction({
              role: name,
              scopes,
              expected_id: role.id,
              expected_scopes: role.scopes ?? [],
            })
          : createRoleAction({ role: name, scopes })
      }
      firstStep={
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
      }
      reviewSubject={(onEdit) => (
        <Wizard.ReviewCard
          icon="user-check"
          title="Name"
          onEdit={onEdit}
          rows={[{ label: 'Role', value: name, mono: true }]}
        />
      )}
    />
  );
}
