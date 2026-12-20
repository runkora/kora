'use client';

import { useState, useMemo } from 'react';
import {
  Badge,
  Button,
  Icon,
  SegmentedControl,
  Stack,
  StatusDot,
  Text,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@runkora/hades';
import { ManagedInGitBadge, PermissionHint, SmartTable } from '@runkora/components';
import type { DataTableColumn } from '@runkora/components';
import { fmtCost } from '@runkora/utils';
import type { VirtualModel } from '../_types/catalog';
import { CATALOG_WRITE_SCOPE, providerTitle } from '../_utils/catalog-constants';
import { StrategyBadge } from './strategy-badge';
import { useHasScope } from '../../../_components/permissions-provider';

interface VirtualModelsSectionProps {
  models: VirtualModel[];
  onSelect: (m: VirtualModel) => void;
  /** False when the platform takes virtual models from the configuration repository only. */
  apiAuthoring?: boolean;
}

function virtualModelMatchesSearch(m: VirtualModel, q: string): boolean {
  return (
    m.family.toLowerCase().includes(q) ||
    m.name.toLowerCase().includes(q) ||
    m.displayName.toLowerCase().includes(q)
  );
}

function VmEffectivePriceCell({ model }: { model: VirtualModel }) {
  if (!model.pricing) {
    return (
      <Stack direction="horizontal" align="center" gap="tight">
        <Icon name="alert-circle" size="2xs" color="status-degraded" />
        <Text size="caption" color="muted">
          Unknown
        </Text>
      </Stack>
    );
  }

  if (model.pricing.non_token_only) {
    return (
      <Tooltip>
        <TooltipTrigger asChild>
          <Button
            variant="muted"
            size="icon-sm"
            aria-label="Non-token pricing — priced by image, request, second, or audio dimensions, not tokens"
          >
            <Icon name="info" size="2xs" color="muted" />
          </Button>
        </TooltipTrigger>
        <TooltipContent>
          Non-token pricing — priced by image, request, second, or audio dimensions, not tokens
        </TooltipContent>
      </Tooltip>
    );
  }

  return (
    <Stack gap="none">
      <Text size="supporting" mono color="foreground">
        {fmtCost(model.pricing.effective_input_cost_per_1m ?? 0)}/1M
      </Text>
      <Text size="caption" color="muted" mono>
        out: {fmtCost(model.pricing.effective_output_cost_per_1m ?? 0)}/1M
      </Text>
    </Stack>
  );
}

const NEW_VIRTUAL_MODEL: VirtualModel = {
  id: '__new__',
  family: '',
  name: '',
  displayName: '',
  description: '',
  strategy: 'priority',
  routes: [],
  enabled: true,
  declared: false,
};

export function VirtualModelsSection({
  models,
  onSelect,
  apiAuthoring = true,
}: VirtualModelsSectionProps) {
  const canWrite = useHasScope(CATALOG_WRITE_SCOPE);
  const [statusFilter, setStatusFilter] = useState<'all' | 'enabled' | 'disabled'>('all');

  const statusCounts = useMemo(
    () => ({
      all: models.length,
      enabled: models.filter((m) => m.enabled).length,
      disabled: models.filter((m) => !m.enabled).length,
    }),
    [models],
  );

  const filteredModels = useMemo(() => {
    if (statusFilter === 'all') return models;
    return models.filter((m) => (statusFilter === 'enabled') === m.enabled);
  }, [models, statusFilter]);

  const columns = useMemo<DataTableColumn<VirtualModel>[]>(
    () => [
      {
        id: 'name',
        header: 'Virtual Model',
        gridWidth: 'minmax(0, 2fr)',
        minWidth: '11rem',
        locked: true,
        sortable: true,
        sortAccessor: (m) => m.name,
        cell: (m) => (
          <Stack gap="tight">
            <Text size="caption" color="subtle">
              {m.family}
            </Text>
            <Stack direction="horizontal" align="center" gap="snug" wrap>
              <Text size="supporting" weight="emphasis" mono>
                {m.name}
              </Text>
              {m.declared && <ManagedInGitBadge repository={m.repository} />}
            </Stack>
            <Text size="caption" color="muted">
              {m.displayName}
            </Text>
          </Stack>
        ),
      },
      {
        id: 'strategy',
        header: 'Strategy',
        gridWidth: '10rem',
        minWidth: '9rem',
        cell: (m) => <StrategyBadge strategy={m.strategy} />,
      },
      {
        id: 'effectivePrice',
        header: 'Effective Price',
        gridWidth: '9rem',
        minWidth: '8rem',
        headerTooltip:
          'The lowest per-1M token price across all token-priced enabled routes, after overrides. Routes without token pricing are excluded.',
        sortable: true,
        sortAccessor: (m) =>
          m.pricing
            ? (m.pricing.effective_input_cost_per_1m ?? 0) +
              (m.pricing.effective_output_cost_per_1m ?? 0)
            : -1,
        cell: (m) => <VmEffectivePriceCell model={m} />,
      },
      {
        id: 'routes',
        header: 'Routes',
        gridWidth: '6rem',
        minWidth: '5rem',
        sortable: true,
        sortAccessor: (m) => m.routes.length,
        cell: (m) => (
          <Stack direction="horizontal" align="center" gap="tight">
            <Text size="supporting">{m.routes.length}</Text>
            <Stack direction="horizontal" gap="tight">
              {m.routes.map((r, ri) => (
                <StatusDot
                  key={r.id || ri}
                  status={r.enabled ? 'healthy' : 'muted'}
                  size="sm"
                  title={`${providerTitle(r.provider)} (${r.enabled ? 'active' : 'disabled'})`}
                />
              ))}
            </Stack>
          </Stack>
        ),
      },
      {
        id: 'status',
        header: 'Status',
        gridWidth: '7rem',
        minWidth: '6rem',
        cell: (m) => (
          <Badge variant={m.enabled ? 'healthy' : 'muted'} shape="pill" size="sm" dot>
            {m.enabled ? 'Enabled' : 'Disabled'}
          </Badge>
        ),
      },
      {
        id: 'chevron',
        header: '',
        pinEnd: true,
        locked: true,
        gridWidth: '2.5rem',
        cell: () => <Icon name="chevron-right" color="muted" />,
      },
    ],
    [],
  );

  return (
    <SmartTable
      tableId="catalogVirtualModels"
      data={filteredModels}
      columns={columns}
      getRowKey={(m) => m.id}
      noun="virtual models"
      searchPlaceholder="Search virtual models…"
      searchFn={virtualModelMatchesSearch}
      defaultSortId="name"
      defaultSortDir="asc"
      emptyMessage="No virtual models configured."
      filteredEmptyMessage="No virtual models match your filters."
      onRowClick={onSelect}
      quickFilters={
        <SegmentedControl
          aria-label="Filter virtual models by status"
          value={statusFilter}
          onChange={(v) => setStatusFilter(v as typeof statusFilter)}
          options={[
            { value: 'all', label: 'All', count: statusCounts.all },
            { value: 'enabled', label: 'Enabled', count: statusCounts.enabled },
            { value: 'disabled', label: 'Disabled', count: statusCounts.disabled },
          ]}
        />
      }
      toolbarActions={
        apiAuthoring ? (
          <PermissionHint
            allowed={canWrite}
            scope={CATALOG_WRITE_SCOPE}
            action="change the model catalog"
          >
            <Button size="sm" disabled={!canWrite} onClick={() => onSelect(NEW_VIRTUAL_MODEL)}>
              <Icon name="plus" size="2xs" />
              New Virtual Model
            </Button>
          </PermissionHint>
        ) : undefined
      }
    />
  );
}
