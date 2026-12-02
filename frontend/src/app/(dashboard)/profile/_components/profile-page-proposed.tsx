'use client';

/**
 * @tier 3: profile-scoped. The profile page redrawn: the person is the page
 * header, and linked accounts, permissions and API keys are three tables in
 * the same table the list pages use.
 */

import { Avatar, Button, CopyButton, DataTable, Heading, Icon, Stack, Text } from '@runkora/hades';
import type { DataTableColumn } from '@runkora/hades';
import { fmtExpiry, isExpired } from '@runkora/utils';
import { ProviderLogo } from '../../integrations/_components/provider-logo';
import { ACCOUNT_KIND, PROVIDER_LABEL } from '../../integrations/_types';
import type { IntegrationProvider } from '../../integrations/_types';
import type { PAT, ScopesExplainResponse } from '../_types';
import { ScopeList } from './scope-list';

/**
 * `linked`: the person signed in to the outside system. `email`: no link, and
 * the integration matches them by the email the outside system has verified.
 * `none`: work they start from that system is recorded with no person.
 */
export type LinkState = 'linked' | 'email' | 'none';

export interface LinkedAccount {
  /** The integration's resource name. */
  integration: string;
  provider: IntegrationProvider;
  /** The outside account the integration connects, e.g. "example-org". */
  account: string;
  state: LinkState;
  /** The person's name in the outside system, when linked or matched. */
  handle?: string;
}

/** Who is signed in: the name as the page title, then the email, the id to copy, and the tenant. */
function ProfileHeader({
  name,
  email,
  principalId,
  tenantId,
}: {
  name: string;
  email: string;
  principalId: string;
  tenantId: string;
}) {
  return (
    <Stack direction="horizontal" align="center" gap="cozy" minWidth="none">
      <Avatar name={name} size="md" />
      <Stack gap="tight" minWidth="none">
        <Heading variant="title">{name}</Heading>
        {/* Each fact has its own mark and the gap between them does the separating. */}
        <Stack direction="horizontal" align="center" gap="comfortable" wrap>
          <Text as="span" size="supporting" color="subtle">
            {email}
          </Text>
          <Stack direction="horizontal" align="center" gap="tight">
            <Icon name="user" size="xs" color="subtle" label="Principal ID" />
            <Text as="span" mono size="supporting" color="subtle">
              {principalId}
            </Text>
            <CopyButton value={principalId} label="Copy principal ID" />
          </Stack>
          <Stack direction="horizontal" align="center" gap="tight">
            <Icon name="building" size="xs" color="subtle" label="Tenant" />
            <Text as="span" mono size="supporting" color="subtle">
              {tenantId}
            </Text>
          </Stack>
        </Stack>
      </Stack>
    </Stack>
  );
}

const Title = ({ children }: { children: React.ReactNode }) => (
  <Text size="supporting" weight="emphasis">
    {children}
  </Text>
);

function LinkedAccounts({
  accounts,
  pending,
  onLink,
  onUnlink,
}: {
  accounts: LinkedAccount[];
  /** The integration whose sign-in at the outside system is open. */
  pending: string | null;
  onLink: (integration: string) => void;
  onUnlink: (integration: string) => void;
}) {
  const columns: DataTableColumn<LinkedAccount>[] = [
    {
      id: 'account',
      header: 'Account',
      locked: true,
      gridWidth: 'minmax(0, 1fr)',
      minWidth: '14rem',
      cell: (row) => (
        <Stack direction="horizontal" align="center" gap="cozy" grow minWidth="none">
          <ProviderLogo provider={row.provider} />
          <Stack gap="tight" grow minWidth="none">
            <Text size="body" weight="emphasis" truncate title={row.account}>
              {row.account}
            </Text>
            <Text size="caption" color="muted" truncate>
              {ACCOUNT_KIND[row.provider]}
            </Text>
          </Stack>
        </Stack>
      ),
    },
    {
      id: 'link',
      header: 'Link',
      locked: true,
      align: 'right',
      gridWidth: 'minmax(0, 1fr)',
      minWidth: '14rem',
      cell: (row) => {
        const waiting = pending === row.integration;
        return (
          <Stack direction="horizontal" align="center" justify="end" gap="cozy" grow>
            {row.state !== 'none' && (
              <Text size="supporting" color="muted">
                {row.state === 'linked' ? 'Linked as ' : 'Matched by email as '}
                <Text as="span" size="supporting" color="foreground">
                  {row.handle}
                </Text>
              </Text>
            )}
            {row.state === 'linked' ? (
              <Button variant="outline" size="sm" onClick={() => onUnlink(row.integration)}>
                Unlink
              </Button>
            ) : (
              <Button
                variant={row.state === 'none' ? 'default' : 'outline'}
                size="sm"
                disabled={waiting}
                onClick={() => onLink(row.integration)}
              >
                {!waiting && <Icon name="external-link" size="xs" />}
                {waiting
                  ? `Waiting for ${PROVIDER_LABEL[row.provider]}…`
                  : `Link ${PROVIDER_LABEL[row.provider]} account`}
              </Button>
            )}
          </Stack>
        );
      },
    },
  ];
  return (
    <DataTable
      data={accounts}
      columns={columns}
      getRowKey={(row) => row.integration}
      noun="accounts"
      hideHeader
      columnToggle={false}
      toolbarTitle={<Title>Linked accounts</Title>}
      emptyMessage="No integration in this tenant supports account linking."
    />
  );
}

/** One source of permissions: a role the person holds, or a grant made to them. */
interface PermissionSource {
  key: string;
  kind: 'Role' | 'Grant';
  name: string;
  scopes: string[];
}

const PERMISSION_COLUMNS: DataTableColumn<PermissionSource>[] = [
  {
    id: 'source',
    header: 'Granted by',
    locked: true,
    gridWidth: '16rem',
    minWidth: '10rem',
    cell: (row) => (
      <Stack gap="tight" minWidth="none">
        <Text size="supporting" mono weight="emphasis" truncate title={row.name}>
          {row.name}
        </Text>
        <Text size="caption" color="muted">
          {row.kind}
        </Text>
      </Stack>
    ),
  },
  {
    id: 'scopes',
    header: 'Scopes',
    locked: true,
    wrap: true,
    gridWidth: 'minmax(0, 1fr)',
    minWidth: '16rem',
    cell: (row) => <ScopeList scopes={row.scopes} />,
  },
];

function Permissions({ explain }: { explain: ScopesExplainResponse }) {
  const sources: PermissionSource[] = [
    ...explain.from_roles.map((r) => ({
      key: `role:${r.role}`,
      kind: 'Role' as const,
      name: r.role,
      scopes: r.scopes,
    })),
    ...explain.from_grants.map((g) => ({
      key: `grant:${g.grant_id}`,
      kind: 'Grant' as const,
      name: g.grant_id,
      scopes: g.scopes,
    })),
  ];
  const count = explain.effective_scopes.length;
  return (
    <DataTable
      data={sources}
      columns={PERMISSION_COLUMNS}
      getRowKey={(row) => row.key}
      noun="permission sources"
      columnToggle={false}
      toolbarTitle={
        <Stack direction="horizontal" align="baseline" gap="snug">
          <Title>Permissions</Title>
          <Text as="span" size="caption" color="subtle" tabular>
            {count} {count === 1 ? 'scope' : 'scopes'}
          </Text>
        </Stack>
      }
      emptyMessage="No roles or grants. This account has no permissions."
    />
  );
}

const KEY_COLUMNS: DataTableColumn<PAT>[] = [
  {
    id: 'name',
    header: 'Name',
    locked: true,
    gridWidth: '16rem',
    minWidth: '10rem',
    sortable: true,
    sortAccessor: (pat) => pat.name,
    cell: (pat) => (
      <Text size="supporting" mono weight="emphasis" truncate title={pat.name}>
        {pat.name}
      </Text>
    ),
  },
  {
    id: 'scopes',
    header: 'Scopes',
    locked: true,
    wrap: true,
    gridWidth: 'minmax(0, 1fr)',
    minWidth: '14rem',
    cell: (pat) =>
      pat.scopes.length === 0 ? (
        <Text size="supporting" color="subtle">
          All of your permissions
        </Text>
      ) : (
        <ScopeList scopes={pat.scopes} />
      ),
  },
  {
    id: 'expires',
    header: 'Expires',
    locked: true,
    align: 'right',
    gridWidth: '10rem',
    minWidth: '8rem',
    sortable: true,
    sortAccessor: (pat) => pat.expires_at ?? '',
    cell: (pat) =>
      isExpired(pat.expires_at) ? (
        <Text size="supporting" color="status-error">
          Expired {fmtExpiry(pat.expires_at)}
        </Text>
      ) : (
        <Text size="supporting" color="muted">
          {fmtExpiry(pat.expires_at)}
        </Text>
      ),
  },
];

function ApiKeys({ tokens }: { tokens: PAT[] }) {
  return (
    <DataTable
      data={tokens}
      columns={KEY_COLUMNS}
      getRowKey={(pat) => pat.id}
      noun="API keys"
      columnToggle={false}
      toolbarTitle={<Title>API keys</Title>}
      emptyMessage="No API keys."
    />
  );
}

export interface ProfilePageProposedProps {
  name: string;
  email: string;
  principalId: string;
  tenantId: string;
  accounts: LinkedAccount[];
  pending?: string | null;
  onLink: (integration: string) => void;
  onUnlink: (integration: string) => void;
  explain: ScopesExplainResponse;
  tokens: PAT[];
}

export function ProfilePageProposed({
  name,
  email,
  principalId,
  tenantId,
  accounts,
  pending = null,
  onLink,
  onUnlink,
  explain,
  tokens,
}: ProfilePageProposedProps) {
  return (
    <Stack gap="comfortable">
      <ProfileHeader name={name} email={email} principalId={principalId} tenantId={tenantId} />
      <LinkedAccounts accounts={accounts} pending={pending} onLink={onLink} onUnlink={onUnlink} />
      <Permissions explain={explain} />
      <ApiKeys tokens={tokens} />
    </Stack>
  );
}
