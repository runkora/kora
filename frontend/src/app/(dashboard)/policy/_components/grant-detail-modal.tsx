/**
 * @tier 3 — policy-scoped. Everything about one grant, reached by clicking its
 * row. The table clamps scopes to two rows and truncates the principal ID, so
 * this is where the whole grant is readable and the ID can be copied.
 * @promote-to-tier-2 if: another feature needs to show a grant.
 */
'use client';

import { CopyButton, Modal, ModalBody, ModalHeader, Separator, Stack, Text } from '@runkora/hades';
import { ScopeChip } from '@runkora/components';
import { fmtDate } from '@runkora/utils';
import type { Grant } from '../_types';
import type { GrantIdentity, GrantSource } from '../_utils/grant-identity';
import { isGrantEditable } from '../_utils/grant-owner';
import { GrantReviewLinks } from './grant-review-links';
import { GrantOwnerLink } from './grant-owner-link';
import { PrincipalBadge } from '@runkora/components';

const OWNER_NOUN: Record<Grant['principal_type'], string> = {
  AGENT: 'an agent',
  SERVICE: 'a trigger',
  PAT: 'an API key',
  HUMAN: 'a person',
};

function Section({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <Stack padding="snug" gap="tight">
      <Stack paddingInline="snug">
        <Text size="caption" color="muted">
          {label}
        </Text>
      </Stack>
      <Stack paddingInline="snug" gap="tight">
        {children}
      </Stack>
    </Stack>
  );
}

interface GrantDetailModalProps {
  grant: Grant | null;
  identity: GrantIdentity | null;
  /** The trigger source behind the grant's principal, when it is one. */
  source?: GrantSource;
  onClose: () => void;
}

export function GrantDetailModal({ grant, identity, source, onClose }: GrantDetailModalProps) {
  return (
    <Modal open={!!grant} onClose={onClose} size="lg">
      {grant && identity && (
        <>
          <ModalHeader
            title={identity.primary}
            titleAccessory={<PrincipalBadge type={grant.principal_type} />}
            description={
              identity.email ?? (identity.ownerName ? `Owned by ${identity.ownerName}` : undefined)
            }
          />
          <Separator />

          <ModalBody flush gapless constrained>
            <Section label="Principal ID">
              <Stack direction="horizontal" align="start" gap="snug" minWidth="none">
                <Stack grow minWidth="none">
                  <Text size="caption" color="subtle" mono style={{ overflowWrap: 'anywhere' }}>
                    {grant.principal_id}
                  </Text>
                </Stack>
                <CopyButton value={grant.principal_id} label="Copy principal ID" />
              </Stack>
              <GrantReviewLinks grant={grant} />
            </Section>

            {!isGrantEditable(grant) && (
              <>
                <Separator />
                <Section label="Managed by">
                  <Text size="supporting" color="muted">
                    This grant belongs to {OWNER_NOUN[grant.principal_type]} and is read-only here.
                  </Text>
                  <GrantOwnerLink grant={grant} patOwnerId={identity.ownerId} source={source} />
                </Section>
              </>
            )}

            <Separator />

            <Section label="Created">
              <Text size="supporting">{fmtDate(grant.created_at)}</Text>
            </Section>

            <Separator />

            <Section label={`Scopes (${grant.scopes.length})`}>
              {grant.scopes.length > 0 ? (
                <Stack direction="horizontal" gap="tight" wrap>
                  {grant.scopes.map((scope) => (
                    <ScopeChip key={scope} scope={scope} />
                  ))}
                </Stack>
              ) : (
                <Text size="supporting" color="subtle">
                  No scopes.
                </Text>
              )}
            </Section>
          </ModalBody>
        </>
      )}
    </Modal>
  );
}
