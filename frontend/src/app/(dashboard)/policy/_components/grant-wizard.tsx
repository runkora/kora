'use client';

/** @tier 3 — Direct human grants. The person stays fixed when editing. */
import { useState } from 'react';
import { SectionHeading, Wizard } from '@runkora/hades';
import type { PATAttributionEntry } from '../../model-gateway/_services/tokens-server';
import { createGrantAction, updateGrantScopesAction } from '../_actions/grants';
import type { Grant } from '../_types';
import { AccessWizard, type AccessWizardProps } from './access-wizard';
import { UserPicker } from './user-picker';

interface Props extends AccessWizardProps {
  grant?: Grant;
  owner?: PATAttributionEntry;
}

export function GrantWizard({ grant, owner, ...props }: Props) {
  const [picked, setPicked] = useState<PATAttributionEntry | null>(null);
  const user = grant ? owner : picked;
  const id = grant?.principal_id ?? picked?.id ?? '';
  const name = user?.display_name || user?.email || id;
  return (
    <AccessWizard
      {...props}
      kind="grant"
      subject={name}
      initialScopes={grant?.scopes}
      firstHint={id ? undefined : 'Choose a user before you continue.'}
      resetSubject={() => setPicked(null)}
      save={(scopes) =>
        grant
          ? updateGrantScopesAction(grant.id, grant.scopes, scopes)
          : createGrantAction({ principal_type: 'HUMAN', principal_id: id, scopes })
      }
      firstStep={
        <SectionHeading
          icon="user"
          title="User"
          description="Choose the person this grant is for. Manage agent, trigger and token access from the resource that owns it."
        >
          <UserPicker value={id} onChange={(_, person) => setPicked(person)} />
        </SectionHeading>
      }
      reviewSubject={(onEdit) => (
        <Wizard.ReviewCard
          icon="user"
          title="User"
          onEdit={onEdit}
          rows={[
            { label: 'Name', value: name },
            ...(user?.display_name && user.email ? [{ label: 'Email', value: user.email }] : []),
            { label: 'User ID', value: id, mono: true },
          ]}
        />
      )}
    />
  );
}
