'use client';

/** @tier 3 — skills-scoped. Skill adoption by agent and bundle. */
import { Fragment, useState } from 'react';
import {
  Anchor,
  Button,
  Card,
  EmptyState,
  Skeleton,
  CardHeader,
  Grid,
  StatCard,
  Icon,
  InlineSelect,
  Input,
  Progress,
  SegmentedControl,
  Stack,
  Table,
  TableRoot,
  TableHeader,
  TableHead,
  TableBody,
  TableRow,
  TableCell,
  Text,
} from '@runkora/hades';
import { fmtNum as format } from '@runkora/utils';
import { formatRate, usageCount } from '../../../_components/usage-format';
import { ClampedList } from '@runkora/components';
import type { SkillUsageTotals } from '@runkora/shared/api';
import { APP_ROUTES } from '@runkora/lib/routing';
import { HistoryError } from '../../../_components/history-error';
import { useUsage } from '../../../_components/use-usage';
import {
  pageSize,
  skillOutcomes,
  type UsageLoader,
  type SkillHistoryQuery,
  type SkillUsageRun,
  type SkillUsageWindow,
} from '../../../_components/usage-types';

const options = (labels: string[]) => labels.map((label) => ({ label, value: label }));
const timestamp = (at: string) =>
  new Date(at).toLocaleString('en-GB', {
    dateStyle: 'medium',
    timeStyle: 'short',
    timeZone: 'UTC',
  }) + ' UTC';

function statusOf(run: SkillUsageRun) {
  if (!run.commit) return 'Not delivered';
  return run.calls ? 'Used' : 'No use recorded';
}

function RunEvidence({ run }: { run: SkillUsageRun }) {
  return (
    <Stack gap="snug" paddingInline="comfortable">
      <Stack direction="horizontal" align="center" gap="comfortable" wrap>
        <Text size="supporting" mono>
          {run.name}
        </Text>
        <Text size="caption" color="subtle">
          {run.marketplace} {run.commit?.slice(0, 7)}
        </Text>
        <Text size="supporting">
          {run.calls ? usageCount(run.calls, 'invocation') : statusOf(run)}
        </Text>
        {run.agent_slug && (
          <Anchor
            href={APP_ROUTES.agents.run(run.agent_slug, run.id)}
            target="_blank"
            rel="noopener noreferrer"
          >
            Open run ↗
          </Anchor>
        )}
      </Stack>
    </Stack>
  );
}

function UsageSummary({ total }: { total: SkillUsageTotals }) {
  const { attached, used, calls } = total;
  return (
    <Grid cols={{ base: 1, sm: 3 }} gap="comfortable">
      <StatCard
        label="Usage rate"
        value={formatRate(used, attached)}
        detail={format(used) + ' of ' + usageCount(attached, 'run')}
      />
      <StatCard label="Runs with skill attached" value={format(attached)} />
      <StatCard label="Skill invocations" value={format(calls)} />
    </Grid>
  );
}

const initialFilters: SkillHistoryQuery = {
  page: 0,
  query: '',
  outcome: 'All runs',
  agent: '',
  bundle: '',
};

export function SkillUsage({ load }: { load: UsageLoader<SkillHistoryQuery, SkillUsageWindow> }) {
  const [group, setGroup] = useState('Agent');
  const [filters, setFilters] = useState(initialFilters);
  const [selected, setSelected] = useState('');
  const { data, status, pending, retry } = useUsage(load, '30d', filters);
  const { query, outcome, page } = filters;
  const offset = page * pageSize;
  function change(changes: Partial<SkillHistoryQuery>) {
    setSelected('');
    setFilters((previous) => ({ ...previous, page: 0, ...changes }));
  }
  if (status === 403)
    return (
      <EmptyState
        icon="lock"
        title="Skill usage is restricted"
        description="Ask your administrator for access to usage metrics and run history."
      />
    );
  if (!data && status !== null)
    return (
      <Card>
        <CardHeader
          title="Couldn’t load usage"
          action={
            <Button size="sm" onClick={retry}>
              Retry
            </Button>
          }
        />
      </Card>
    );
  if (!data)
    return (
      <Stack role="status" aria-label="Loading skill usage" gap="comfortable">
        <Grid cols={{ base: 1, sm: 3 }} gap="comfortable">
          {[0, 1, 2].map((id) => (
            <Skeleton key={id} shape="block" size="xl" />
          ))}
        </Grid>
        <Skeleton shape="block" size="xl" />
        <Skeleton shape="block" size="xl" />
      </Stack>
    );
  if (!data.total.attached) return <Text color="muted">No runs with this skill attached.</Text>;
  const groups = group === 'Agent' ? data.agents : data.bundles;
  const field = group === 'Agent' ? 'agent' : 'bundle';
  const filter = filters[field];
  const focus = groups.find((entry) => entry.key === filter);
  const { matches, runs } = data;
  const ready = !pending && status === null;
  return (
    <Stack gap="comfortable">
      <UsageSummary total={data.total} />
      <Card>
        <CardHeader
          compact
          title="Skill usage"
          action={
            <SegmentedControl
              aria-label="Group by"
              options={options(['Agent', 'Bundle'])}
              value={group}
              onChange={(value) => {
                setGroup(value);
                change({ agent: '', bundle: '' });
              }}
            />
          }
        />
        <TableRoot>
          <Table aria-label="Usage breakdown">
            <TableHeader>
              <TableRow>
                <TableHead>{group}</TableHead>
                <TableHead align="right">Attached runs</TableHead>
                <TableHead align="right">Runs with use</TableHead>
                <TableHead style={{ width: '23%' }}>Usage rate</TableHead>
                <TableHead align="right">Invocations</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {groups.map((g) => {
                const { key, attached, used, calls, latest } = g;
                const active = filter === key;
                return (
                  <TableRow key={key} data-selected={active}>
                    <TableCell>
                      <Button
                        variant="ghost"
                        size="tile"
                        aria-pressed={active}
                        onClick={() => {
                          change({ [field]: active ? '' : key });
                        }}
                      >
                        <Text as="span" size="supporting" align="start" weight="emphasis">
                          {g.name}
                        </Text>
                        <Icon
                          name={active ? 'chevron-down' : 'chevron-right'}
                          color="subtle"
                          size="xs"
                        />
                      </Button>
                      {latest && (
                        <Text size="caption" color="subtle">
                          Last used {timestamp(latest)}
                        </Text>
                      )}
                    </TableCell>
                    <TableCell align="right">{format(attached)}</TableCell>
                    <TableCell align="right">{format(used)}</TableCell>
                    <TableCell>
                      <Stack direction="horizontal" align="center" gap="snug">
                        <Stack grow>
                          <Progress
                            size="sm"
                            label={g.name + ' usage'}
                            max={attached}
                            value={used}
                          />
                        </Stack>
                        <Text size="supporting" tabular>
                          {formatRate(used, attached)}
                        </Text>
                      </Stack>
                    </TableCell>
                    <TableCell align="right">{format(calls)}</TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </TableRoot>
      </Card>
      <Card>
        <CardHeader
          compact
          title={focus ? 'Runs · ' + focus.name : 'Run history'}
          description={pending ? 'Loading…' : !ready ? undefined : usageCount(matches, 'run')}
          action={
            <Stack direction="horizontal" align="center" gap="snug" wrap>
              <Stack style={{ width: 170 }}>
                <Input
                  compact
                  type="search"
                  aria-label="Find runs"
                  placeholder="Run or agent"
                  value={query}
                  onChange={(e) => {
                    change({ query: e.target.value });
                  }}
                />
              </Stack>
              <InlineSelect
                aria-label="Filter runs"
                value={outcome}
                options={options(['All runs', ...skillOutcomes.map(({ label }) => label)])}
                onValueChange={(v) => {
                  change({ outcome: v });
                }}
              />
              {(filter || query || outcome !== 'All runs') && (
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => {
                    change(initialFilters);
                  }}
                >
                  Reset
                </Button>
              )}
            </Stack>
          }
          divider
        />
        <TableRoot>
          <Table aria-label="Run history" aria-busy={pending} style={{ tableLayout: 'fixed' }}>
            <TableHeader>
              <TableRow>
                {['Run', 'Agent', 'Bundle', 'Invocations'].map((label) => (
                  <TableHead key={label}>{label}</TableHead>
                ))}
              </TableRow>
            </TableHeader>
            <TableBody>
              {status !== null && (
                <TableRow>
                  <TableCell colSpan={4}>
                    <HistoryError retry={retry} />
                  </TableCell>
                </TableRow>
              )}
              {pending && (
                <TableRow>
                  <TableCell colSpan={4}>
                    <Skeleton shape="block" size="xl" />
                  </TableCell>
                </TableRow>
              )}
              {ready && matches === 0 && (
                <TableRow>
                  <TableCell colSpan={4}>No runs match these filters.</TableCell>
                </TableRow>
              )}
              {ready &&
                runs.map((run) => (
                  <Fragment key={run.id}>
                    <TableRow data-selected={selected === run.id}>
                      <TableCell>
                        <Button
                          variant="ghost"
                          size="tile"
                          aria-expanded={selected === run.id}
                          style={{ maxWidth: '100%' }}
                          onClick={() => setSelected(selected === run.id ? '' : run.id)}
                        >
                          <Text
                            as="span"
                            align="start"
                            size="supporting"
                            truncate
                            title={run.title}
                          >
                            {run.title}
                          </Text>
                          <Icon
                            name={selected === run.id ? 'chevron-down' : 'chevron-right'}
                            size="xs"
                            color="subtle"
                          />
                        </Button>
                      </TableCell>
                      <TableCell>
                        <Text size="supporting" truncate title={run.agent}>
                          {run.agent}
                        </Text>
                      </TableCell>
                      <TableCell>
                        <ClampedList
                          noun="bundles"
                          items={run.bundles}
                          getKey={(name) => name}
                          maxRows={1}
                          renderItem={(name) => (
                            <Text size="supporting" truncate title={name}>
                              {name}
                            </Text>
                          )}
                        />
                      </TableCell>
                      <TableCell>{run.calls ? format(run.calls) : statusOf(run)}</TableCell>
                    </TableRow>
                    {selected === run.id && (
                      <TableRow>
                        <TableCell colSpan={4}>
                          <RunEvidence run={run} />
                        </TableCell>
                      </TableRow>
                    )}
                  </Fragment>
                ))}
            </TableBody>
          </Table>
        </TableRoot>
        {ready && matches > pageSize && (
          <Stack
            direction="horizontal"
            align="center"
            justify="between"
            paddingInline="comfortable"
            paddingBlock="snug"
          >
            <Text size="caption" color="muted">
              {format(offset + 1)}–{format(Math.min(matches, offset + pageSize))} of{' '}
              {format(matches)}
            </Text>
            <Stack direction="horizontal" gap="snug">
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label="Previous page"
                disabled={!offset}
                onClick={() => change({ page: page - 1 })}
              >
                <Icon name="chevron-left" size="xs" />
              </Button>
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label="Next page"
                disabled={offset + pageSize >= matches}
                onClick={() => change({ page: page + 1 })}
              >
                <Icon name="chevron-right" size="xs" />
              </Button>
            </Stack>
          </Stack>
        )}
      </Card>
    </Stack>
  );
}
