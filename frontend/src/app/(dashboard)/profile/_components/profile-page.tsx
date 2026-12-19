'use client';

/**
 * @tier 3 — profile-scoped. The signed-in person as the page header, then
 * linked accounts, permissions and API keys as three tables.
 */

import { useEffect, useState } from 'react';
import {
  Alert,
  Avatar,
  Button,
  Callout,
  ConfirmDialog,
  CopyButton,
  DataTable,
  Heading,
  Icon,
  Skeleton,
  Stack,
  Text,
} from '@runkora/hades';
import type { DataTableColumn } from '@runkora/hades';
import {
  ACCOUNT_KIND,
  PROVIDER_LABEL,
  ProviderLogo,
  ScopeChipList,
  scopeColumnFilter,
} from '@runkora/components';
import { useCompactTable } from '@runkora/components/use-compact-table';
import { loadErrorMessage } from '@runkora/lib/load-error';
import { APP_ROUTES } from '@runkora/lib/routing';
import type { ListPATsResult } from '@runkora/server/services/identity-server';
import type { IntegrationLink } from '@runkora/shared/api';
import { fmtExpiry, isExpired } from '@runkora/utils';
import { usePermissions } from '../../_components/permissions-provider';
import { useLinkedAccounts } from '../_hooks/use-linked-accounts';
import type { LinkedAccountsState } from '../_hooks/use-linked-accounts';
import type { LinkNotice, PAT, ScopesExplainResponse } from '../_types';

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
          <Stack direction="horizontal" align="center" gap="tight" minWidth="none">
            <Icon name="user" size="xs" color="subtle" label="User ID" />
            <Text as="span" mono size="supporting" color="subtle">
              {principalId}
            </Text>
            <CopyButton value={principalId} label="Copy user ID" />
          </Stack>
          <Stack direction="horizontal" align="center" gap="tight" minWidth="none">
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

/** A table's body when its data could not be loaded. */
const TableError = ({ children }: { children: React.ReactNode }) => (
  <Text size="supporting" color="status-error" align="center">
    {children}
  </Text>
);

/** One line for each reason a link did not happen, by the code the backend or the callback gives. */
const LINK_ERRORS: Record<string, string> = {
  account_already_linked: 'That account is already linked to another person.',
  wrong_organization: "That account is not in the integration's organization.",
  conflict: 'Another link was in progress. Try again.',
  sign_in_failed: 'The provider refused the sign-in.',
  linking_unavailable: 'Linking is not available for this integration.',
  linking_not_supported: 'Linking is not available for this integration.',
  forbidden: 'Someone else started this sign-in.',
  person_required: 'Sign in as a person to link an account.',
  invalid_state: 'The sign-in expired. Link the account again.',
  unauthorized: 'Session expired. Sign in again.',
  cancelled: 'The sign-in was cancelled.',
};

/** What an unlink changes. A Slack integration can also match a sender by the email Slack confirmed. */
function unlinkDescription(link: IntegrationLink): string {
  const unlinked = `Later events from ${link.external_display_name} in ${link.display_name} are no longer matched to you through this link.`;
  return link.provider === 'slack'
    ? `${unlinked} If the integration matches by email, they can still be matched to you by email.`
    : unlinked;
}

/** The line for a code from the address bar. A code such as `__proto__` is no key of the table. */
function linkErrorLine(code: string, fallback: string): string {
  return (Object.hasOwn(LINK_ERRORS, code) ? LINK_ERRORS[code] : undefined) ?? fallback;
}

/** The result of a sign-in that just came back, or a sign-in that could not start. */
function LinkNoticeBanner({
  notice,
  links,
  startError,
}: {
  notice: LinkNotice | null;
  links: IntegrationLink[] | null;
  startError: string | null;
}) {
  if (startError !== null) {
    return (
      <Alert variant="error">
        {linkErrorLine(startError, 'Could not start the sign-in. Try again.')}
      </Alert>
    );
  }
  if (notice === null) return null;
  if ('error' in notice) {
    return (
      <Alert variant="error">
        {linkErrorLine(notice.error, 'Could not link the account. Try again.')}
      </Alert>
    );
  }
  // Said only while the list confirms it: the address alone is not proof of a link.
  const link = links?.find((l) => l.integration === notice.linked && l.state === 'linked');
  if (!link) return null;
  return (
    <Callout variant="success">
      <Text size="supporting">
        {PROVIDER_LABEL[link.provider]} account linked as {link.external_display_name}.
      </Text>
    </Callout>
  );
}

/** Keep the table toolbar and loading states while stacking a record into one cell. */
function compactColumn<T>(
  id: string,
  header: string,
  cell: DataTableColumn<T>['cell'],
): DataTableColumn<T> {
  return { id, header, wrap: true, gridWidth: '1fr', cell };
}

function LinkedAccounts({
  compact,
  accounts,
  onUnlink,
}: {
  compact: boolean;
  accounts: LinkedAccountsState;
  onUnlink: (link: IntegrationLink) => void;
}) {
  const [account, link]: [DataTableColumn<IntegrationLink>, DataTableColumn<IntegrationLink>] = [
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
            <Text size="body" weight="emphasis" truncate title={row.display_name}>
              {row.display_name}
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
      // Twice the account's share: "Linked by email as" and the button sit on one line.
      gridWidth: 'minmax(0, 2fr)',
      minWidth: '14rem',
      cell: (row) => {
        const waiting = accounts.starting === row.integration;
        return (
          <Stack
            direction="horizontal"
            align="center"
            justify={compact ? 'between' : 'end'}
            gap="cozy"
            grow
            wrap
          >
            {row.state !== 'none' && (
              <Text size="supporting" color="muted">
                {row.state === 'linked' ? 'Linked as ' : 'Linked by email as '}
                <Text as="span" size="supporting" color="foreground">
                  {row.external_display_name}
                </Text>
              </Text>
            )}
            {row.state === 'linked' ? (
              <Button
                variant="outline"
                size="sm"
                disabled={accounts.starting !== null}
                onClick={() => onUnlink(row)}
              >
                Unlink
              </Button>
            ) : (
              <Button
                variant={row.state === 'none' ? 'default' : 'outline'}
                size="sm"
                disabled={accounts.starting !== null}
                onClick={() => void accounts.link(row.integration)}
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
  // The section shows only when some integration offers linking.
  if (accounts.links?.length === 0 && !accounts.loadError) return null;
  return (
    <DataTable
      data={accounts.links ?? []}
      columns={
        compact
          ? [
              compactColumn<IntegrationLink>('account', 'Account', (row) => (
                <Stack gap="cozy">
                  {account.cell(row)}
                  {link.cell(row)}
                </Stack>
              )),
            ]
          : [account, link]
      }
      getRowKey={(row) => row.integration}
      noun="accounts"
      hideHeader
      columnToggle={false}
      toolbarTitle={<Title>Linked accounts</Title>}
      error={
        accounts.loadError && (
          <TableError>{loadErrorMessage(accounts.loadError.status, 'linked accounts')}</TableError>
        )
      }
      bodyState={
        accounts.links === null && !accounts.loadError ? (
          <Skeleton shape="line" width="full" size="lg" />
        ) : undefined
      }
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

function permissionColumns(
  sources: PermissionSource[],
  compact: boolean,
): DataTableColumn<PermissionSource>[] {
  const [source, scopes]: [DataTableColumn<PermissionSource>, DataTableColumn<PermissionSource>] = [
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
      filter: scopeColumnFilter(sources, (row) => row.scopes),
      cell: (row) => <ScopeChipList scopes={row.scopes} maxRows={1} />,
    },
  ];
  if (!compact) return [source, scopes];
  return [
    {
      ...compactColumn<PermissionSource>('scopes', 'Granted by and scopes', (row) => (
        <Stack gap="snug">
          <Stack direction="horizontal" align="center" justify="between" gap="snug">
            <Text mono size="supporting" weight="emphasis" truncate title={row.name}>
              {row.name}
            </Text>
            <Text size="caption" color="muted">
              {row.kind}
            </Text>
          </Stack>
          {scopes.cell(row)}
        </Stack>
      )),
      filter: scopes.filter,
    },
  ];
}

function Permissions({
  explain,
  compact,
}: {
  compact: boolean;
  explain: ProfilePageProps['explain'];
}) {
  // The session's own scopes stand in when the breakdown by role and grant cannot be read.
  const { scopes: cachedScopes } = usePermissions();
  const sources: PermissionSource[] = explain.ok
    ? [
        ...explain.data.from_roles.map((r) => ({
          key: `role:${r.role}`,
          kind: 'Role' as const,
          name: r.role,
          scopes: r.scopes,
        })),
        ...explain.data.from_grants.map((g) => ({
          key: `grant:${g.grant_id}`,
          kind: 'Grant' as const,
          name: g.grant_id,
          scopes: g.scopes,
        })),
      ]
    : [];
  const count = explain.ok ? explain.data.effective_scopes.length : cachedScopes.length;
  return (
    <DataTable
      data={sources}
      columns={permissionColumns(sources, compact)}
      getRowKey={(row) => row.key}
      noun="permission sources"
      columnToggle={false}
      hideHeader={sources.length === 0}
      toolbarTitle={
        <Stack direction="horizontal" align="baseline" gap="snug">
          <Title>Permissions</Title>
          <Text as="span" size="caption" color="subtle" tabular>
            {count} {count === 1 ? 'scope' : 'scopes'}
          </Text>
        </Stack>
      }
      emptyMessage="No permissions."
      error={
        !explain.ok && (
          <Stack gap="comfortable">
            <TableError>{loadErrorMessage(explain.status, 'roles and grants')}</TableError>
            {cachedScopes.length > 0 && <ScopeChipList scopes={cachedScopes} maxRows={1} />}
          </Stack>
        )
      }
    />
  );
}

const [keyName, keyScopes, keyExpiry]: [
  DataTableColumn<PAT>,
  DataTableColumn<PAT>,
  DataTableColumn<PAT>,
] = [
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
          No scopes
        </Text>
      ) : (
        <ScopeChipList scopes={pat.scopes} maxRows={1} />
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

const KEY_COLUMNS = [keyName, keyScopes, keyExpiry];
const COMPACT_KEYS: DataTableColumn<PAT>[] = [
  {
    ...compactColumn<PAT>('name', 'Name and scopes', (pat) => (
      <Stack gap="snug">
        <Stack direction="horizontal" align="center" justify="between" gap="tight" wrap>
          {keyName.cell(pat)}
          <Text size="caption" color={isExpired(pat.expires_at) ? 'status-error' : 'muted'}>
            {isExpired(pat.expires_at) ? 'Expired ' : pat.expires_at ? 'Expires ' : ''}
            {fmtExpiry(pat.expires_at)}
          </Text>
        </Stack>
        {keyScopes.cell(pat)}
      </Stack>
    )),
    sortable: true,
    sortAccessor: keyName.sortAccessor,
  },
];

function ApiKeys({ tokens, compact }: { tokens: ListPATsResult; compact: boolean }) {
  const keys = tokens.ok ? tokens.tokens : [];
  return (
    <DataTable
      data={keys}
      columns={compact ? COMPACT_KEYS : KEY_COLUMNS}
      getRowKey={(pat) => pat.id}
      noun="API keys"
      columnToggle={false}
      hideHeader={keys.length === 0}
      toolbarTitle={<Title>API keys</Title>}
      emptyMessage="No API keys."
      error={!tokens.ok && <TableError>{loadErrorMessage(tokens.status, 'API keys')}</TableError>}
    />
  );
}

export interface ProfilePageProps {
  /** The person, from identity, or from the session when identity is unavailable. */
  name: string;
  email: string;
  principalId: string;
  tenantId: string;
  explain:
    { ok: true; data: ScopesExplainResponse } | { ok: false; status: number; message: string };
  tokens: ListPATsResult;
  /** The result of a link sign-in that just returned to this page. */
  notice?: LinkNotice | null;
}

export function ProfilePage({
  name,
  email,
  principalId,
  tenantId,
  explain,
  tokens,
  notice = null,
}: ProfilePageProps) {
  const accounts = useLinkedAccounts();
  const { ref, compact } = useCompactTable(704);
  const [unlinking, setUnlinking] = useState<IntegrationLink | null>(null);
  const [confirming, setConfirming] = useState(false);
  const [unlinkFailed, setUnlinkFailed] = useState(false);

  // The notice is shown once: a reload of the page does not repeat it.
  useEffect(() => {
    if (notice !== null) window.history.replaceState(null, '', APP_ROUTES.profile);
  }, [notice]);

  // Opening and closing both clear the failure of an earlier attempt.
  const openUnlink = (link: IntegrationLink | null) => {
    setUnlinking(link);
    setUnlinkFailed(false);
  };
  const closeUnlink = () => openUnlink(null);
  const confirmUnlink = async () => {
    if (unlinking === null) return;
    setConfirming(true);
    const error = await accounts.unlink(unlinking.integration);
    setConfirming(false);
    if (error === null) closeUnlink();
    else setUnlinkFailed(true);
  };

  return (
    <Stack ref={ref} gap="comfortable" minWidth="none" style={{ overflowWrap: 'anywhere' }}>
      <ProfileHeader name={name} email={email} principalId={principalId} tenantId={tenantId} />
      <LinkNoticeBanner notice={notice} links={accounts.links} startError={accounts.startError} />
      <LinkedAccounts compact={compact} accounts={accounts} onUnlink={openUnlink} />
      <Permissions compact={compact} explain={explain} />
      <ApiKeys compact={compact} tokens={tokens} />

      <ConfirmDialog
        open={unlinking !== null}
        onClose={closeUnlink}
        title={unlinking ? `Unlink ${PROVIDER_LABEL[unlinking.provider]} account` : ''}
        description={unlinking ? unlinkDescription(unlinking) : ''}
        confirmLabel="Unlink"
        onConfirm={() => void confirmUnlink()}
        confirming={confirming}
        error={unlinkFailed ? 'Could not unlink the account. Try again.' : null}
      />
    </Stack>
  );
}
