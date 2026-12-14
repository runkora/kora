'use client';

/** @tier 3 — skills/bundles/[bundle]-scoped. Expand a run to inspect each attached skill. */
import { useState } from 'react';
import {
  Anchor,
  Button,
  DataTable,
  type DataTableColumn,
  type DataTableServerFilter,
  Grid,
  Icon,
  Input,
  Stack,
  Skeleton,
  Text,
} from '@runkora/hades';
import { fmtNum as fmt } from '@runkora/utils';
import { usageCount } from '../../../_components/usage-format';
import {
  type RunHref,
  pageSize,
  invocationOptions,
  type UsageWindow,
  type RunFilters,
  type HistoryQuery,
} from '../../../_types/usage';
import { HistoryError } from '../../../_components/history-error';
import { APP_ROUTES } from '@runkora/lib/routing';

const started = new Intl.DateTimeFormat('en-GB', {
  day: 'numeric',
  month: 'short',
  hour: '2-digit',
  minute: '2-digit',
  timeZone: 'UTC',
}).format;
type Run = UsageWindow['runs'][number];
type Props = {
  data: UsageWindow;
  runHref?: RunHref;
  pending: boolean;
  error: boolean;
  retry: () => void;
  filters: HistoryQuery;
  onChange: (changes: Partial<HistoryQuery>) => void;
  onPage: (n: number) => void;
};

function SkillCalls({ href, used }: { href: string; used: Run['skills'] }) {
  return (
    <Stack
      direction="horizontal"
      align="start"
      gap="comfortable"
      paddingBlock="snug"
      paddingInline="comfortable"
    >
      <Stack grow>
        {used.length ? (
          <Grid cols={{ base: 1, lg: 2 }} gap="snug">
            {used.map(({ key, name, count }) => (
              <Stack key={key} direction="horizontal" align="center" gap="snug">
                <Text size="supporting" truncate title={name}>
                  {name}
                </Text>
                <Stack noWrap>
                  <Text tabular size="caption" color="muted">
                    {usageCount(count, 'invocation')}
                  </Text>
                </Stack>
              </Stack>
            ))}
          </Grid>
        ) : (
          <Text size="supporting" color="muted">
            No skill invocations recorded.
          </Text>
        )}
      </Stack>
      <Anchor href={href} target="_blank" rel="noopener noreferrer">
        Open run ↗
      </Anchor>
    </Stack>
  );
}

export function RunHistory({
  data,
  pending,
  error,
  retry,
  filters,
  onChange,
  onPage,
  runHref,
}: Props) {
  const [open, setOpen] = useState('');
  const { page, query, sort, dir } = filters;
  function change(changes: Partial<HistoryQuery>) {
    setOpen('');
    onChange(changes);
  }
  function toggle(field: keyof RunFilters, value: string) {
    const current = filters[field];
    change({
      [field]: current.includes(value)
        ? current.filter((item) => item !== value)
        : [...current, value],
    });
  }
  const choices = {
    agents: data.agents,
    skills: data.skills,
    invocations: invocationOptions.map(({ label: name }) => ({ key: name, name })),
  };
  function filter(field: keyof RunFilters): DataTableServerFilter {
    const values = choices[field].map(({ key, name }) => ({ label: name, value: key }));
    if (field !== 'invocations') values.sort((a, b) => a.label.localeCompare(b.label));
    return {
      mode: 'server',
      searchable: field !== 'invocations',
      options: values,
      selected: new Set(filters[field]),
      onToggle: (value) => toggle(field, value),
      onClear: () => change({ [field]: [] }),
    };
  }
  const active = (['agents', 'skills', 'invocations'] as const).flatMap((field) =>
    filters[field].map((value) => ({
      field,
      value,
      label: choices[field].find((entry) => entry.key === value)?.name ?? value,
    })),
  );
  const columns: DataTableColumn<Run>[] = [
    {
      id: 'id',
      header: 'Run',
      gridWidth: '94px',
      cell: (run) => (
        <Stack direction="horizontal" align="center" gap="snug">
          <Icon name={open === run.id ? 'chevron-down' : 'chevron-right'} size="xs" />
          <Text mono size="supporting" truncate title={run.id}>
            #{run.id.slice(0, 8)}
          </Text>
        </Stack>
      ),
    },
    {
      id: 'at',
      header: 'Started (UTC)',
      gridWidth: '132px',
      sortable: true,
      sortAccessor: (run) => run.at,
      cell: (run) => <Text size="supporting">{started(run.at)}</Text>,
    },
    {
      id: 'agent',
      header: 'Agent',
      gridWidth: '1fr',
      minWidth: '104px',
      filter: filter('agents'),
      cell: (run) => (
        <Text truncate size="supporting" title={run.agent}>
          {run.agent}
        </Text>
      ),
    },
    {
      id: 'skills',
      header: 'Skills used',
      gridWidth: '1.25fr',
      minWidth: '132px',
      filter: filter('skills'),
      cell: (run) => {
        const used = run.skills;
        return (
          <Text size="supporting" truncate title={used.map((s) => s.name).join(', ')}>
            {used.length > 1 ? used.length + ' skills' : (used[0]?.name ?? '—')}
          </Text>
        );
      },
    },
    {
      id: 'calls',
      header: 'Invocations',
      align: 'right',
      gridWidth: '147px',
      sortable: true,
      sortAccessor: (run) => run.calls,
      filter: filter('invocations'),
      cell: (run) => (
        <Text tabular size="supporting">
          {fmt(run.calls)}
        </Text>
      ),
    },
  ];

  return (
    <Stack gap="none">
      <DataTable
        noun="Run history"
        data={pending || error ? [] : data.runs}
        bodyState={
          error ? (
            <HistoryError retry={retry} />
          ) : pending ? (
            <Stack role="status" aria-label="Loading run history" padding="comfortable">
              <Skeleton shape="block" size="xl" />
            </Stack>
          ) : undefined
        }
        columns={columns}
        columnToggle={false}
        getRowKey={(run) => run.id}
        rowLabel={(run) => 'Run ' + run.id}
        expandedKeys={new Set([open])}
        onExpandedChange={(id, expanded) => setOpen(expanded ? id : '')}
        renderExpanded={(run) => (
          <SkillCalls
            href={runHref?.(run) ?? APP_ROUTES.agents.run(run.agent_slug, run.id)}
            used={run.skills}
          />
        )}
        defaultSortId={sort}
        defaultSortDir={dir}
        onSortChange={(id, dir) => change({ sort: id === 'calls' ? 'calls' : 'at', dir })}
        emptyMessage="No runs match these filters."
        filteredEmptyMessage="No runs match these filters."
        toolbarTitle={
          <Stack gap="none">
            <Text weight="emphasis">Run history</Text>
            <Text size="caption" color="muted">
              {pending ? 'Loading…' : error ? null : usageCount(data.matches, 'run')}
            </Text>
          </Stack>
        }
        quickFilters={active.map(({ field, value, label }) => (
          <Button
            key={field + value}
            size="xs"
            variant="accent-outline"
            aria-label={'Remove ' + label}
            onClick={() => toggle(field, value)}
          >
            <Text size="caption" truncate title={label} style={{ maxWidth: 180 }}>
              {label}
            </Text>
            <Icon name="close" size="xs" />
          </Button>
        ))}
        toolbarActions={
          <Stack direction="horizontal" gap="snug" align="center">
            <Stack style={{ width: 165 }}>
              <Input
                compact
                type="search"
                aria-label="Find runs"
                placeholder="Run ID"
                value={query}
                onChange={(e) => change({ query: e.target.value })}
              />
            </Stack>
            {(active.length > 0 || query) && (
              <Button
                size="sm"
                variant="ghost"
                onClick={() => change({ query: '', skills: [], agents: [], invocations: [] })}
              >
                Reset
              </Button>
            )}
          </Stack>
        }
      />
      {!pending && !error && data.matches > 0 && (
        <Stack
          direction="horizontal"
          justify="between"
          align="center"
          paddingInline="comfortable"
          paddingBlock="cozy"
        >
          <Text size="caption" color="muted">
            {fmt(page * pageSize + 1)}–{fmt(page * pageSize + data.runs.length)} of{' '}
            {fmt(data.matches)}
          </Text>
          <Stack direction="horizontal" gap="snug">
            <Button
              variant="ghost"
              size="sm"
              disabled={!page}
              onClick={() => {
                setOpen('');
                onPage(page - 1);
              }}
            >
              Previous
            </Button>
            <Button
              variant="ghost"
              size="sm"
              disabled={(page + 1) * pageSize >= data.matches}
              onClick={() => {
                setOpen('');
                onPage(page + 1);
              }}
            >
              Next
            </Button>
          </Stack>
        </Stack>
      )}
    </Stack>
  );
}
