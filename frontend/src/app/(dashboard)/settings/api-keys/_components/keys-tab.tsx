'use client';

import { useMemo, useState } from 'react';
import Link from 'next/link';
import { useRouter } from 'next/navigation';
import {
  Alert,
  Badge,
  Button,
  ConfirmDialog,
  DataTable,
  EmptyState,
  Icon,
  PageSectionHeader,
  Stack,
  Text,
  type DataTableColumn,
} from '@runkora/hades';
import {
  PermissionNotice,
  scopeColumnFilter,
  type ScopeOption,
  EventHistoryLink,
} from '@runkora/components';
import { useCompactTable } from '@runkora/components/use-compact-table';
import { loadErrorMessage } from '@runkora/lib/load-error';
import { APP_ROUTES } from '@runkora/lib/routing';
import type { ListPATsResult } from '@runkora/server/services/identity-server';
import type { PAT } from '@runkora/shared/api';
import { fmtExpiry, isExpired } from '@runkora/utils';
import { revokeToken } from '../_actions/tokens';
import type { IntegrationInfo } from '@runkora/components/permissions/permission-model';
import {
  assignmentGroups,
  PermissionPreview,
  permissionMatches,
} from '@runkora/components/permissions/permission-preview';
import { ApiKeyWizard } from './api-key-wizard';

interface KeysTabProps {
  email: string;
  tokens: ListPATsResult;
  effectiveScopes: string[] | null;
  scopeOptions: ScopeOption[];
  integrations?: IntegrationInfo[];
}

function keyStatus(key: PAT) {
  if (key.revoked_at) return 'Revoked';
  return isExpired(key.expires_at) ? 'Expired' : 'Active';
}

function statusBadge(key: PAT) {
  const status = keyStatus(key);
  return (
    <Badge
      variant={status === 'Active' ? 'healthy' : status === 'Expired' ? 'error' : 'secondary'}
      size="sm"
      dot={status === 'Active'}
    >
      {status}
    </Badge>
  );
}

function keyName(key: PAT) {
  return (
    <Text size="supporting" mono weight="emphasis" truncate title={key.name}>
      {key.name}
    </Text>
  );
}

export function KeysTab({
  email,
  tokens,
  effectiveScopes,
  scopeOptions,
  integrations,
}: KeysTabProps) {
  const router = useRouter();
  const { ref, compact } = useCompactTable(1080);
  const [wizard, setWizard] = useState<{ editing?: PAT; source?: PAT } | null>(null);
  const [candidate, setCandidate] = useState<PAT | null>(null);
  const [revoking, setRevoking] = useState(false);
  const [revokeError, setRevokeError] = useState<string | null>(null);
  const keys = tokens.ok ? tokens.tokens : [];
  const groups = useMemo(
    () => assignmentGroups(tokens.ok ? tokens.tokens : [], scopeOptions, integrations),
    [tokens, scopeOptions, integrations],
  );

  function keyScopes(key: PAT) {
    return <PermissionPreview name={key.name} groups={groups} scopes={key.scopes ?? []} />;
  }

  const canAssign = !!effectiveScopes?.length;
  const description = 'Scripts and tools use these keys to call platform APIs as ' + email + '.';

  async function revoke() {
    if (!candidate || revoking) return;
    setRevoking(true);
    setRevokeError(null);
    try {
      const result = await revokeToken(candidate.id);
      if (!result.ok) {
        setRevokeError(result.message);
        return;
      }
      setCandidate(null);
      router.refresh();
    } catch {
      setRevokeError('Could not revoke the key. Check your connection and try again.');
    } finally {
      setRevoking(false);
    }
  }

  function actions(key: PAT) {
    return (
      <Stack direction="horizontal" gap="tight" align="center">
        <EventHistoryLink kind="key" id={key.id} iconLabel={'Find events for ' + key.name} />
        <Button asChild variant="ghost" size="icon-sm">
          <Link
            href={APP_ROUTES.modelGateway.logs + '?key=' + encodeURIComponent(key.id)}
            title="View inference logs"
            aria-label={'View inference logs for ' + key.name}
          >
            <Icon name="scroll-text" size="2xs" />
          </Link>
        </Button>
        <Button
          variant="ghost"
          size="icon-sm"
          title="Use as starting point"
          aria-label={'Use ' + key.name + ' as starting point'}
          disabled={!canAssign || !key.scopes?.length}
          onClick={() => setWizard({ source: key })}
        >
          <Icon name="copy" size="2xs" />
        </Button>
        <Button
          variant="ghost"
          size="icon-sm"
          title="Edit permissions"
          aria-label={'Edit permissions for ' + key.name}
          disabled={!canAssign || keyStatus(key) !== 'Active' || typeof key.revision !== 'string'}
          onClick={() => setWizard({ editing: key })}
        >
          <Icon name="edit" size="2xs" />
        </Button>
        <Button
          variant="ghost"
          size="icon-sm"
          title="Revoke key"
          aria-label={'Revoke key ' + key.name}
          disabled={!!key.revoked_at}
          onClick={() => setCandidate(key)}
        >
          <Icon name="trash" size="2xs" />
        </Button>
      </Stack>
    );
  }

  const name: DataTableColumn<PAT> = {
    id: 'name',
    header: 'Name',
    gridWidth: '13rem',
    sortable: true,
    sortAccessor: (key) => key.name,
    cell: keyName,
  };
  const columns: DataTableColumn<PAT>[] = compact
    ? [
        {
          ...name,
          header: 'API key',
          gridWidth: '1fr',
          wrap: true,
          cell: (key) => (
            <Stack gap="snug" minWidth="none">
              <Stack direction="horizontal" align="center" justify="between" gap="snug">
                {keyName(key)}
                {statusBadge(key)}
              </Stack>
              {keyScopes(key)}
              <Stack direction="horizontal" align="center" justify="between" gap="tight" wrap>
                <Stack gap="tight">
                  <Text size="caption" color="muted">
                    Created {fmtExpiry(key.created_at)}
                  </Text>
                  <Text size="caption" color="muted">
                    {key.revoked_at
                      ? `Revoked ${fmtExpiry(key.revoked_at)}`
                      : key.expires_at
                        ? `${isExpired(key.expires_at) ? 'Expired' : 'Expires'} ${fmtExpiry(key.expires_at)}`
                        : 'Never expires'}
                  </Text>
                </Stack>
                {actions(key)}
              </Stack>
            </Stack>
          ),
        },
      ]
    : [
        name,
        {
          id: 'status',
          header: 'Status',
          gridWidth: '7rem',
          sortable: true,
          sortAccessor: keyStatus,
          cell: statusBadge,
        },
        {
          id: 'scopes',
          header: 'Permissions',
          gridWidth: 'minmax(0, 1fr)',
          wrap: true,
          filter: scopeColumnFilter(keys, (key) => key.scopes ?? []),
          cell: keyScopes,
        },
        {
          id: 'created',
          header: 'Created',
          gridWidth: '8rem',
          sortable: true,
          sortAccessor: (key) => key.created_at,
          cell: (key) => fmtExpiry(key.created_at),
        },
        {
          id: 'expires',
          header: 'Expires',
          gridWidth: '8rem',
          sortable: true,
          sortAccessor: (key) => key.expires_at,
          cell: (key) => fmtExpiry(key.expires_at),
        },
        { id: 'actions', header: '', gridWidth: '12rem', cell: actions },
      ];

  return (
    <Stack ref={ref} gap="comfortable" minWidth="none" style={{ overflowWrap: 'anywhere' }}>
      <Stack gap="snug">
        <PageSectionHeader
          title="API keys"
          description={compact ? undefined : description}
          action={
            <Button size="sm" disabled={!canAssign} onClick={() => setWizard({})}>
              <Icon name="plus" />
              Create key
            </Button>
          }
        />
        {compact && (
          <Text size="supporting" color="muted">
            {description}
          </Text>
        )}
      </Stack>
      {!canAssign &&
        (effectiveScopes ? (
          <PermissionNotice>
            You need at least one permission to create a key or edit its permissions.
          </PermissionNotice>
        ) : (
          <Alert variant="error">
            Could not load your permissions. Reload the page to create or edit a key.
          </Alert>
        ))}
      {canAssign &&
        keys.some((key) => keyStatus(key) === 'Active' && typeof key.revision !== 'string') && (
          <Alert variant="info">
            Some keys are missing their current revision. Refresh the page to edit their
            permissions.
          </Alert>
        )}
      {!tokens.ok ? (
        <Alert variant="error">{loadErrorMessage(tokens.status, 'API keys')}</Alert>
      ) : !keys.length ? (
        <EmptyState
          icon="key"
          title="No API keys yet"
          description="Use a separate key for each tool so you can revoke its access independently."
        />
      ) : (
        <DataTable
          data={keys}
          columns={columns}
          getRowKey={(key) => key.id}
          noun="API keys"
          columnToggle={false}
          searchPlaceholder="Search keys or scopes…"
          searchFn={(key, q) =>
            key.name.toLowerCase().includes(q) || permissionMatches(groups, key.scopes ?? [], q)
          }
          filteredEmptyMessage="No matching API keys."
        />
      )}
      {wizard && (
        <ApiKeyWizard
          {...wizard}
          integrations={integrations}
          keys={keys}
          availableScopes={effectiveScopes ?? []}
          scopeOptions={scopeOptions}
          onClose={() => setWizard(null)}
          onSaved={() => router.refresh()}
        />
      )}
      <ConfirmDialog
        open={!!candidate}
        title="Revoke API key"
        description="Any tool using this key will lose access immediately. This cannot be undone."
        confirmLabel="Revoke key"
        confirming={revoking}
        error={revokeError}
        onConfirm={() => void revoke()}
        onClose={() => {
          if (!revoking) {
            setCandidate(null);
            setRevokeError(null);
          }
        }}
      >
        {candidate && (
          <Stack gap="snug">
            <Text size="supporting" mono weight="emphasis">
              {candidate.name}
            </Text>
            {keyScopes(candidate)}
          </Stack>
        )}
      </ConfirmDialog>
    </Stack>
  );
}
