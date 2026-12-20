'use client';

import type { IntegrationInfo } from '@runkora/components/permissions/permission-model';
import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { useRouter } from 'next/navigation';
import {
  Callout,
  Alert,
  Button,
  Card,
  CardContent,
  Grid,
  Icon,
  Input,
  Stack,
  Text,
  PageSectionHeader,
  EmptyState,
  ConfirmDialog,
} from '@runkora/hades';
import { GrantsPagination } from '@runkora/components/grants-pagination';
import { PermissionPreview, SmartTable } from '@runkora/components';
import type { DataTableColumn, ScopeOption } from '@runkora/components';
import type {
  PATAttributionEntry,
  PATGrantAttribution,
} from '@runkora/server/services/tokens-server';
import type { Grant, PrincipalType } from '../_types';
import { resolveGrantIdentity } from '../_utils/grant-identity';
import type { GrantSource } from '../_utils/grant-identity';
import { isGrantEditable } from '../_utils/grant-owner';

import { deleteGrantAction } from '../_actions/grants';
import { useHasScope } from '../../_components/permissions-provider';
import { fmtDate } from '@runkora/utils';
import { PrincipalBadge, principalLabel, ScopeChip, scopeColumnFilter } from '@runkora/components';
import { FilterChip } from '@runkora/components';
import { GrantWizard } from './grant-wizard';
import { GrantDetailModal } from './grant-detail-modal';
import { GrantReviewLinks } from './grant-review-links';
import { GrantOwnerLink } from './grant-owner-link';
import { ViewToggle } from '@runkora/components';
import { PermissionHint } from '@runkora/components';

const PRINCIPAL_TYPES: PrincipalType[] = ['AGENT', 'HUMAN', 'PAT', 'SERVICE'];

function grantMatches(
  g: Grant,
  q: string,
  patAttribution: Record<string, PATGrantAttribution>,
  userAttribution: Record<string, PATAttributionEntry>,
  sources: Record<string, GrantSource>,
): boolean {
  const identity = resolveGrantIdentity(g, patAttribution, userAttribution, sources);
  return (
    identity.primary.toLowerCase().includes(q) ||
    (identity.email?.toLowerCase().includes(q) ?? false) ||
    (identity.ownerName?.toLowerCase().includes(q) ?? false) ||
    (identity.ownerEmail?.toLowerCase().includes(q) ?? false) ||
    g.principal_id.toLowerCase().includes(q) ||
    g.principal_type.toLowerCase().includes(q) ||
    principalLabel(g.principal_type).toLowerCase().includes(q) ||
    g.scopes.some((s) => s.toLowerCase().includes(q))
  );
}

// ── Props ────────────────────────────────────────────────────────────────────

interface GrantsTabProps {
  initialGrants: Grant[];
  availableScopes: string[];
  /** Effective permissions of the administrator making the change. */
  viewerScopes?: string[];
  integrations?: IntegrationInfo[];
  scopesError?: string | null;
  /** The vocabulary entries behind `availableScopes`, so the wizard can group and describe them. */
  scopeOptions?: ScopeOption[];
  patAttribution: Record<string, PATGrantAttribution>;
  userAttribution: Record<string, PATAttributionEntry>;
  /** The trigger source behind each `trigger-source:<id>` principal. */
  sourceAttribution?: Record<string, GrantSource>;
  initialError: string | null;
  page: number;
  limit: number;
  total: number;
}

const NO_SOURCES: Record<string, GrantSource> = {};

// ── Component ────────────────────────────────────────────────────────────────

export function GrantsTab({
  initialGrants,
  availableScopes,
  scopeOptions,
  integrations,
  viewerScopes,
  scopesError,
  patAttribution,
  userAttribution,
  sourceAttribution = NO_SOURCES,
  initialError,
  page,
  limit,
  total,
}: GrantsTabProps) {
  const router = useRouter();
  const canWrite = useHasScope('platform:grants:write');
  const [grants, setGrants] = useState(initialGrants);
  const [error, setError] = useState(initialError);

  // Sync error state when parent re-renders with new error
  useEffect(() => {
    setError(initialError);
  }, [initialError]);
  const [search, setSearch] = useState('');
  const [typeFilter, setTypeFilter] = useState<PrincipalType | 'all'>('all');
  const [viewMode, setViewMode] = useState<'cards' | 'list'>('cards');
  const [editing, setEditing] = useState<Grant | null>(null);
  const [creating, setCreating] = useState(false);
  const [selectedGrant, setSelectedGrant] = useState<Grant | null>(null);
  const [deleteCandidate, setDeleteCandidate] = useState<Grant | null>(null);
  const [deletingId, setDeletingId] = useState<string | null>(null);
  const [deleteError, setDeleteError] = useState<string | null>(null);

  // Sync with server on navigation
  useEffect(() => {
    setGrants(initialGrants);
  }, [initialGrants]);

  const typeCounts = useMemo(() => {
    const counts: Record<string, number> = {};
    for (const g of grants) {
      counts[g.principal_type] = (counts[g.principal_type] ?? 0) + 1;
    }
    return counts;
  }, [grants]);

  const filtered = useMemo(() => {
    let result = grants;
    if (typeFilter !== 'all') {
      result = result.filter((g) => g.principal_type === typeFilter);
    }
    if (search) {
      const q = search.toLowerCase();
      result = result.filter((g) =>
        grantMatches(g, q, patAttribution, userAttribution, sourceAttribution),
      );
    }
    return result;
  }, [grants, search, typeFilter, patAttribution, userAttribution, sourceAttribution]);

  const handleDeleteConfirm = useCallback(
    async (id: string) => {
      setDeletingId(id);
      setDeleteError(null);
      const result = await deleteGrantAction(id);
      if (result.ok) {
        setDeleteCandidate(null);
        setDeletingId(null);
        router.refresh();
      } else {
        setDeleteError(result.message);
        setDeletingId(null);
      }
    },
    [router],
  );

  return (
    <Stack gap="comfortable">
      {/* Header */}
      <PageSectionHeader
        title="Direct grants"
        description="Review permissions assigned directly to people, agents, triggers and API keys."
        action={
          <PermissionHint allowed={canWrite} scope="platform:grants:write" action="create grants">
            <Button size="sm" disabled={!canWrite} onClick={() => setCreating(true)}>
              <Icon name="plus" />
              Create Grant
            </Button>
          </PermissionHint>
        }
      />

      {/* Info box */}
      <Callout>
        <Text size="caption" color="muted">
          Create, edit and delete grants for people here. Agent, trigger and API key grants are
          managed from the corresponding agent, trigger or API key.
          {total > limit && ' Search and filters apply to the current page only.'}
        </Text>
      </Callout>

      {error && (
        <Alert variant="error">
          <Icon name="triangle-alert" color="status-error" />
          <Text size="caption" color="status-error">
            {error}
          </Text>
        </Alert>
      )}

      {/* Search + filter chips + view toggle — card mode only; list mode toolbar is owned by DataTable */}
      {viewMode === 'cards' && (
        <>
          <Stack direction="horizontal" align="center" justify="between">
            <Stack asChild grow maxWidth="compact">
              <Input
                placeholder="Search grants..."
                value={search}
                onChange={(e) => setSearch(e.target.value)}
              />
            </Stack>
            <ViewToggle viewMode={viewMode} onToggle={setViewMode} />
          </Stack>

          <Stack direction="horizontal" align="center" justify="between">
            <Stack direction="horizontal" align="center" gap="snug" wrap>
              <FilterChip
                label="All"
                count={grants.length}
                active={typeFilter === 'all'}
                onClick={() => setTypeFilter('all')}
              />
              {PRINCIPAL_TYPES.map((type) => (
                <FilterChip
                  key={type}
                  label={principalLabel(type)}
                  count={typeCounts[type] ?? 0}
                  active={typeFilter === type}
                  onClick={() => setTypeFilter(type)}
                />
              ))}
            </Stack>
            <Text size="caption" color="subtle">
              {filtered.length} shown, {total} total
            </Text>
          </Stack>
        </>
      )}

      {/* Content */}
      {viewMode === 'cards' ? (
        filtered.length === 0 ? (
          search || typeFilter !== 'all' ? (
            <EmptyState
              icon="search"
              title="No matches"
              description="No grants match your current filters. Try adjusting your search or clearing the filter."
            />
          ) : (
            <EmptyState
              icon="shield-check"
              title="No grants yet"
              description="Grants assign scopes directly to principals. Create your first grant to give a person access to specific operations."
              action={
                <PermissionHint
                  allowed={canWrite}
                  scope="platform:grants:write"
                  action="create grants"
                >
                  <Button size="sm" disabled={!canWrite} onClick={() => setCreating(true)}>
                    <Icon name="plus" />
                    Create Grant
                  </Button>
                </PermissionHint>
              }
            />
          )
        ) : (
          <GrantCardGrid
            scopeOptions={scopeOptions}
            integrations={integrations}
            grants={filtered}
            patAttribution={patAttribution}
            userAttribution={userAttribution}
            sources={sourceAttribution}
            onEdit={setEditing}
            onDelete={setDeleteCandidate}
            canWrite={canWrite}
          />
        )
      ) : (
        <GrantTable
          scopeOptions={scopeOptions}
          integrations={integrations}
          grants={grants}
          patAttribution={patAttribution}
          userAttribution={userAttribution}
          sources={sourceAttribution}
          onSelect={setSelectedGrant}
          onEdit={setEditing}
          onDelete={setDeleteCandidate}
          canWrite={canWrite}
          viewToggle={<ViewToggle viewMode={viewMode} onToggle={setViewMode} />}
        />
      )}

      {/* Pagination */}
      <GrantsPagination page={page} limit={limit} total={total} />

      {/* Delete confirmation modal */}
      <ConfirmDialog
        open={!!deleteCandidate}
        title="Delete Grant"
        description={
          deleteCandidate?.budget
            ? 'Removing this grant also removes the attached inference limit. This action cannot be undone.'
            : 'Remove this grant? This action cannot be undone.'
        }
        confirmLabel="Delete"
        size="md"
        confirming={deletingId === deleteCandidate?.id}
        error={deleteError}
        onConfirm={() => deleteCandidate && void handleDeleteConfirm(deleteCandidate.id)}
        onClose={() => {
          setDeleteCandidate(null);
          setDeleteError(null);
        }}
      >
        {deleteCandidate && (
          <Card subtle>
            <CardContent padded compact>
              <Stack gap="snug">
                <Stack direction="horizontal" align="center" gap="snug">
                  <PrincipalBadge type={deleteCandidate.principal_type} />
                  <Text size="caption" mono weight="emphasis">
                    {deleteCandidate.principal_id}
                  </Text>
                </Stack>
                <Stack direction="horizontal" gap="tight" wrap>
                  {deleteCandidate.scopes.map((s) => (
                    <ScopeChip key={s} scope={s} />
                  ))}
                </Stack>
              </Stack>
            </CardContent>
          </Card>
        )}
      </ConfirmDialog>

      <GrantDetailModal
        grant={selectedGrant}
        identity={
          selectedGrant
            ? resolveGrantIdentity(
                selectedGrant,
                patAttribution,
                userAttribution,
                sourceAttribution,
              )
            : null
        }
        source={selectedGrant ? sourceAttribution[selectedGrant.principal_id] : undefined}
        onClose={() => setSelectedGrant(null)}
      />

      {(creating || editing) && (
        <GrantWizard
          grant={editing ?? undefined}
          owner={editing ? userAttribution[editing.principal_id] : undefined}
          availableScopes={availableScopes}
          scopeOptions={scopeOptions}
          viewerScopes={viewerScopes}
          integrations={integrations}
          scopesError={scopesError}
          onClose={() => {
            setCreating(false);
            setEditing(null);
          }}
          onSaved={() => router.refresh()}
        />
      )}
    </Stack>
  );
}

function GrantActions({
  grant,
  canWrite,
  onEdit,
  onDelete,
}: {
  grant: Grant;
  canWrite: boolean;
  onEdit: (grant: Grant) => void;
  onDelete: (grant: Grant) => void;
}) {
  return (
    <Stack
      direction="horizontal"
      align="center"
      gap="tight"
      onClick={(event) => event.stopPropagation()}
    >
      <PermissionHint allowed={canWrite} scope="platform:grants:write" action="edit grants">
        <Button
          variant="ghost"
          size="icon-sm"
          disabled={!canWrite}
          onClick={() => onEdit(grant)}
          aria-label="Edit grant"
        >
          <Icon name="edit" size="2xs" />
        </Button>
      </PermissionHint>
      <PermissionHint allowed={canWrite} scope="platform:grants:write" action="delete grants">
        <Button
          variant="ghost"
          size="icon-sm"
          disabled={!canWrite}
          onClick={() => onDelete(grant)}
          aria-label="Delete grant"
        >
          <Icon name="trash" size="2xs" />
        </Button>
      </PermissionHint>
    </Stack>
  );
}

// ── Card grid view ──────────────────────────────────────────────────────────

function GrantCardGrid({
  grants,
  scopeOptions,
  integrations,
  patAttribution,
  userAttribution,
  sources,
  onEdit,
  onDelete,
  canWrite,
}: {
  grants: Grant[];
  scopeOptions?: ScopeOption[];
  integrations?: IntegrationInfo[];
  patAttribution: Record<string, PATGrantAttribution>;
  userAttribution: Record<string, PATAttributionEntry>;
  sources: Record<string, GrantSource>;
  onEdit: (grant: Grant) => void;
  onDelete: (grant: Grant) => void;
  canWrite: boolean;
}) {
  return (
    <Grid cols={{ base: 1, sm: 2 }} gap="comfortable">
      {grants.map((grant) => {
        const identity = resolveGrantIdentity(grant, patAttribution, userAttribution, sources);
        const owner = [identity.ownerName, identity.ownerEmail].filter(Boolean).join(' · ');
        const secondary =
          identity.email ||
          owner ||
          (identity.rawId !== identity.primary ? identity.rawId : undefined);
        return (
          <Card key={grant.id} column>
            <Stack gap="cozy" padding="comfortable" minWidth="none">
              <Stack direction="horizontal" align="center" justify="between" gap="snug">
                <Stack minWidth="none" gap="tight">
                  <Stack direction="horizontal" align="center" gap="snug" minWidth="none">
                    <PrincipalBadge type={grant.principal_type} />
                    <Text
                      size="supporting"
                      mono={grant.principal_type !== 'HUMAN'}
                      weight="strong"
                      title={identity.primary}
                      truncate
                    >
                      {identity.primary}
                    </Text>
                  </Stack>
                  {secondary && (
                    <Text size="caption" color="muted" truncate title={secondary}>
                      {secondary}
                    </Text>
                  )}
                </Stack>
                {isGrantEditable(grant) && (
                  <GrantActions
                    grant={grant}
                    canWrite={canWrite}
                    onEdit={onEdit}
                    onDelete={onDelete}
                  />
                )}
              </Stack>
              <PermissionPreview
                scopeOptions={scopeOptions}
                scopes={grant.scopes}
                name={identity.primary}
                integrations={integrations}
              />
              <Stack direction="horizontal" justify="between" gap="snug" align="center" wrap>
                <GrantReviewLinks grant={grant} />
                {!isGrantEditable(grant) && (
                  <GrantOwnerLink
                    grant={grant}
                    patOwnerId={identity.ownerId}
                    source={sources[grant.principal_id]}
                  />
                )}
              </Stack>
            </Stack>
          </Card>
        );
      })}
    </Grid>
  );
}

// ── Table view ──────────────────────────────────────────────────────────────

const TYPE_OPTIONS = PRINCIPAL_TYPES.map((value) => ({ value, label: principalLabel(value) }));

function GrantTable({
  grants,
  scopeOptions,
  integrations,
  patAttribution,
  userAttribution,
  sources,
  onSelect,
  onEdit,
  onDelete,
  canWrite,
  viewToggle,
}: {
  grants: Grant[];
  scopeOptions?: ScopeOption[];
  integrations?: IntegrationInfo[];
  patAttribution: Record<string, PATGrantAttribution>;
  userAttribution: Record<string, PATAttributionEntry>;
  sources: Record<string, GrantSource>;
  onSelect: (grant: Grant) => void;
  onEdit: (grant: Grant) => void;
  onDelete: (grant: Grant) => void;
  canWrite: boolean;
  viewToggle: React.ReactNode;
}) {
  const columns = useMemo<DataTableColumn<Grant>[]>(
    () => [
      {
        id: 'principal',
        header: 'Principal',
        minWidth: '7rem',
        gridWidth: 'minmax(0, 2fr)',
        locked: true,
        sortable: true,
        sortAccessor: (g) =>
          resolveGrantIdentity(g, patAttribution, userAttribution, sources).primary,
        cell: (g) => {
          const identity = resolveGrantIdentity(g, patAttribution, userAttribution, sources);
          return (
            <Stack gap="none">
              <Text size="caption" mono={g.principal_type !== 'HUMAN'} weight="emphasis">
                {identity.primary}
              </Text>
              {identity.email && (
                <Text size="caption" color="muted">
                  {identity.email}
                </Text>
              )}
              {identity.ownerName && (
                <Text size="caption" color="muted">
                  {identity.ownerEmail
                    ? `${identity.ownerName} · ${identity.ownerEmail}`
                    : identity.ownerName}
                </Text>
              )}
            </Stack>
          );
        },
      },
      {
        id: 'id',
        header: 'ID',
        minWidth: '5rem',
        gridWidth: 'minmax(0, 1.2fr)',
        cell: (g) => {
          const { rawId, primary } = resolveGrantIdentity(
            g,
            patAttribution,
            userAttribution,
            sources,
          );
          const id = rawId ?? primary;
          return (
            <Stack noWrap>
              <Text size="caption" color="subtle" mono>
                {id}
              </Text>
            </Stack>
          );
        },
      },
      {
        id: 'type',
        header: 'Type',
        minWidth: '4.5rem',
        gridWidth: '6rem',
        sortable: true,
        sortAccessor: (g) => g.principal_type,
        filter: {
          mode: 'client',
          options: TYPE_OPTIONS,
          filterFn: (g, selected) => selected.has(g.principal_type),
        },
        cell: (g) => <PrincipalBadge type={g.principal_type} />,
      },
      {
        id: 'scopes',
        header: 'Permissions',
        minWidth: '16rem',
        gridWidth: 'minmax(0, 3fr)',
        wrap: true,
        filter: scopeColumnFilter(grants, (g) => g.scopes),
        cell: (g) => (
          <PermissionPreview
            scopeOptions={scopeOptions}
            name={resolveGrantIdentity(g, patAttribution, userAttribution, sources).primary}
            scopes={g.scopes}
            integrations={integrations}
          />
        ),
      },
      {
        id: 'created',
        header: 'Created',
        minWidth: '5.5rem',
        gridWidth: '6rem',
        sortable: true,
        sortAccessor: (g) => g.created_at,
        cell: (g) => (
          <Stack noWrap>
            <Text size="caption" color="subtle">
              {fmtDate(g.created_at)}
            </Text>
          </Stack>
        ),
      },
      {
        id: 'actions',
        header: '',
        pinEnd: true,
        locked: true,
        gridWidth: '7rem',
        cell: (g) =>
          isGrantEditable(g) ? (
            <GrantActions grant={g} canWrite={canWrite} onEdit={onEdit} onDelete={onDelete} />
          ) : (
            <GrantOwnerLink
              grant={g}
              patOwnerId={patAttribution[g.principal_id]?.owner?.id}
              source={sources[g.principal_id]}
            />
          ),
      },
    ],
    [
      onEdit,
      onDelete,
      canWrite,
      patAttribution,
      userAttribution,
      sources,
      grants,
      integrations,
      scopeOptions,
    ],
  );

  return (
    <SmartTable
      tableId="policyGrants"
      data={grants}
      columns={columns}
      getRowKey={(g) => g.id}
      noun="grants"
      onRowClick={onSelect}
      rowLabel={(g) =>
        `View details for ${resolveGrantIdentity(g, patAttribution, userAttribution, sources).primary}`
      }
      searchPlaceholder="Search grants…"
      searchFn={(g, q) => grantMatches(g, q, patAttribution, userAttribution, sources)}
      defaultSortId="principal"
      defaultSortDir="asc"
      emptyMessage="No grants yet."
      filteredEmptyMessage="No grants match your filters."
      toolbarActions={viewToggle}
    />
  );
}
