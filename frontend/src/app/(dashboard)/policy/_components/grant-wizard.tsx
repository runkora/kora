'use client';

/** @tier 3 — Direct human grants. The person stays fixed when editing. */
import { useState } from 'react';
import { Button, SectionHeading, Stack, Text, Wizard } from '@runkora/hades';
import type { PATAttributionEntry } from '@runkora/server/services/tokens-server';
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
      firstHint={id ? undefined : 'Choose a person before you continue.'}
      resetSubject={() => setPicked(null)}
      save={(scopes) =>
        grant
          ? updateGrantScopesAction(grant.id, grant.scopes, scopes)
          : createGrantAction({ principal_type: 'HUMAN', principal_id: id, scopes })
      }
      firstStep={
        <SectionHeading
          icon="user"
          title="Person"
          description="Choose who will receive this grant."
        >
          {picked && (
            <Stack direction="horizontal" align="center" justify="between" gap="snug">
              <Stack role="status" gap="tight" minWidth="none" style={{ overflowWrap: 'anywhere' }}>
                <Text size="caption" color="muted">
                  Selected person
                </Text>
                <Text size="supporting" weight="heavy">
                  {name}
                </Text>
                {picked.display_name && (
                  <Text size="caption" color="muted">
                    {picked.email || picked.id}
                  </Text>
                )}
              </Stack>
              <Button size="sm" variant="outline" onClick={() => setPicked(null)}>
                Change
              </Button>
            </Stack>
          )}
          <UserPicker
            value={id}
            onChange={(_, person) => setPicked(person)}
            onDenied={() => setPicked(null)}
          />
        </SectionHeading>
      }
      reviewSubject={(onEdit) => (
        <Wizard.ReviewCard
          icon="user"
          title="Person"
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
