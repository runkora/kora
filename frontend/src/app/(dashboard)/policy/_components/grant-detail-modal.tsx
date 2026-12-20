/**
 * @tier 3 — Identify a grant and inspect its permissions before acting.
 * @promote-to-tier-2 if: another feature needs to show a grant.
 */
'use client';

import {
  Card,
  CardContent,
  CopyButton,
  Modal,
  ModalBody,
  ModalHeader,
  Separator,
  Stack,
  Text,
} from '@runkora/hades';
import { type PermissionGroup, PrincipalBadge } from '@runkora/components';
import { PermissionPreview } from '@runkora/components/permissions/permission-preview';
import { fmtDate } from '@runkora/utils';
import type { Grant } from '../_types';
import type { GrantIdentity, GrantSource } from '../_utils/grant-identity';
import { isGrantEditable } from '../_utils/grant-owner';
import { GrantReviewLinks } from './grant-review-links';
import { GrantOwnerLink } from './grant-owner-link';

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

function PrincipalId({ value }: { value: string }) {
  return (
    <Stack direction="horizontal" align="start" gap="snug" minWidth="none">
      <Stack grow minWidth="none">
        <Text size="caption" color="subtle" mono style={{ overflowWrap: 'anywhere' }}>
          {value}
        </Text>
      </Stack>
      <CopyButton value={value} label="Copy principal ID" />
    </Stack>
  );
}

interface GrantSummaryProps {
  grant: Grant;
  identity: GrantIdentity;
  groups: PermissionGroup[];
}

export function GrantSummary({ grant, identity, groups }: GrantSummaryProps) {
  return (
    <Card subtle>
      <CardContent padded compact>
        <Stack gap="snug" minWidth="none" style={{ overflowWrap: 'anywhere' }}>
          {identity.primary !== grant.principal_id && (
            <Stack gap="tight">
              <Text size="supporting" weight="strong">
                {identity.primary}
              </Text>
              {identity.email && (
                <Text size="caption" color="muted">
                  {identity.email}
                </Text>
              )}
            </Stack>
          )}
          <PrincipalId value={grant.principal_id} />
          <Text size="caption" color="muted">
            Grant ID · {grant.id}
          </Text>
          <Separator />
          <PermissionPreview name={identity.primary} groups={groups} scopes={grant.scopes} />
        </Stack>
      </CardContent>
    </Card>
  );
}

interface GrantDetailModalProps {
  grant: Grant | null;
  identity: GrantIdentity | null;
  groups: PermissionGroup[];
  /** The trigger source behind the grant's principal, when it is one. */
  source?: GrantSource;
  onClose: () => void;
}

export function GrantDetailModal({
  grant,
  identity,
  groups,
  source,
  onClose,
}: GrantDetailModalProps) {
  return (
    <Modal
      open={!!grant}
      onClose={onClose}
      size="lg"
      accessibleDescription={
        identity?.email || identity?.ownerName
          ? undefined
          : 'Review this grant and its permissions.'
      }
    >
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
              <PrincipalId value={grant.principal_id} />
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
              <Text size="caption" color="muted" style={{ overflowWrap: 'anywhere' }}>
                Grant ID · {grant.id}
              </Text>
            </Section>

            <Separator />

            <Section label="Permissions">
              <PermissionPreview name={identity.primary} groups={groups} scopes={grant.scopes} />
            </Section>
          </ModalBody>
        </>
      )}
    </Modal>
  );
}
