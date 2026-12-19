'use client';

/**
 * @tier 3 — profile-scoped. Personal links to external accounts.
 */

import { useEffect, useState } from 'react';
import {
  Alert,
  EmptyState,
  Button,
  Callout,
  ConfirmDialog,
  DataTable,
  PageSectionHeader,
  Icon,
  Skeleton,
  Stack,
  Text,
} from '@runkora/hades';
import type { DataTableColumn } from '@runkora/hades';
import { ACCOUNT_KIND, PROVIDER_LABEL, ProviderLogo } from '@runkora/components';
import { useCompactTable } from '@runkora/components/use-compact-table';
import { loadErrorMessage } from '@runkora/lib/load-error';
import { APP_ROUTES } from '@runkora/lib/routing';
import type { IntegrationLink } from '@runkora/shared/api';

import { useLinkedAccounts } from '../_hooks/use-linked-accounts';
import type { LinkedAccountsState } from '../_hooks/use-linked-accounts';
import type { LinkNotice } from '../_types';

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

  if (accounts.links?.length === 0 && !accounts.loadError)
    return (
      <EmptyState
        icon="webhook"
        title="No accounts available"
        description="When your organisation enables account linking for an integration, it will appear here."
      />
    );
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
      toolbarTitle={<Title>Available integrations</Title>}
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

export function ConnectedAccounts({ notice = null }: { notice?: LinkNotice | null }) {
  const accounts = useLinkedAccounts();
  const { ref, compact } = useCompactTable(704);
  const [unlinking, setUnlinking] = useState<IntegrationLink | null>(null);
  const [confirming, setConfirming] = useState(false);
  const [unlinkFailed, setUnlinkFailed] = useState(false);

  // The notice is shown once: a reload of the page does not repeat it.
  useEffect(() => {
    if (notice !== null) window.history.replaceState(null, '', APP_ROUTES.connectedAccounts);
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
      <PageSectionHeader
        title="Connected accounts"
        description="Connect external accounts so the console can identify runs you start through these services."
      />
      <LinkNoticeBanner notice={notice} links={accounts.links} startError={accounts.startError} />
      <LinkedAccounts compact={compact} accounts={accounts} onUnlink={openUnlink} />
      {accounts.links?.length ? (
        <Text size="supporting" color="muted">
          Connecting an account leaves your platform permissions unchanged.
          {accounts.links.some((l) => l.state === 'email')
            ? ' Some accounts are matched automatically by verified email.'
            : ''}
        </Text>
      ) : null}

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
