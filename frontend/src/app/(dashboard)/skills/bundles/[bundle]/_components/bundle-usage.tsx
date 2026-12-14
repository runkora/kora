'use client';

/** @tier 3 — skills/bundles/[bundle]-scoped. Bundle metrics and expandable run history. */
import { useState, useRef } from 'react';
import { Bar, BarChart, CartesianGrid, Tooltip, XAxis, YAxis } from 'recharts';
import {
  Button,
  Card,
  CardContent,
  CardHeader,
  ChartContainer,
  ChartTooltipContent,
  EmptyState,
  Grid,
  Icon,
  Progress,
  SegmentedControl,
  Skeleton,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableColumnHeader,
  TableHead,
  TableHeader,
  TableRoot,
  TableRow,
  Text,
  donutSegmentColor,
} from '@runkora/hades';
import { fmtNum as fmt } from '@runkora/utils';
import { formatRate, usageRate } from '../../../_components/usage-format';
import { StatTile } from '@runkora/components';
import { PERIOD_OPTIONS, type Period } from '../../../../agents/_lib/spend';
import { BundleUsageSkeleton } from './bundle-usage-skeleton';
import { RunHistory } from './run-history';
import {
  initialHistory,
  previewRows,
  type HistoryQuery,
  type RunFilters,
  type UsageWindow,
  type UsageLoader,
  type RunHref,
} from '../../../_components/usage-types';
import { useUsage } from '../../../_components/use-usage';

const date = (ms: number) =>
  new Date(ms).toLocaleDateString('en-GB', {
    month: 'short',
    day: 'numeric',
    timeZone: 'UTC',
  });
const config = {
  used: { label: 'Used', color: donutSegmentColor(0) },
  other: { label: 'No use recorded', color: donutSegmentColor(1) },
};

function Summary({
  data,
  period,
  inspect,
}: {
  data: UsageWindow;
  period: Period;
  inspect: (outcome: string) => void;
}) {
  const { total, buckets } = data;
  const hourly = period === '24h';
  const points = buckets.map((b) => ({
    ...b,
    other: b.attached - b.used,
    label: hourly ? new Date(b.at).toISOString().slice(11, 16) : date(b.at),
  }));
  return (
    <Grid cols={{ base: 1, xl: 2 }} gap="comfortable">
      <Grid cols={{ base: 1, sm: 2 }} gap="comfortable">
        <StatTile
          label="Bundle usage rate"
          value={formatRate(total.used, total.attached)}
          segments={[
            { label: 'used', value: total.used, text: fmt(total.used) },
            {
              label: 'no use recorded',
              value: total.attached - total.used,
              text: fmt(total.attached - total.used),
            },
          ]}
          period="Runs with bundle"
          trailing={fmt(total.attached)}
        />
        <StatTile
          label="Skill invocations"
          value={fmt(total.calls)}
          period="Runs repeating a skill"
          trailing={fmt(data.repeats)}
        >
          <Stack gap="snug">
            {['One invocation', 'Multiple invocations'].map((label, i) => (
              <Button
                key={label}
                fullWidth
                variant="ghost"
                size="tile"
                onClick={() => inspect(label)}
              >
                <Stack grow direction="horizontal" justify="between" align="center">
                  <Text color="muted" size="caption">
                    {i ? 'Runs with multiple calls' : 'Runs with one call'}
                  </Text>
                  <Stack direction="horizontal" gap="snug" align="center">
                    <Text tabular size="supporting">
                      {fmt(i ? total.used - data.single : data.single)}
                    </Text>
                    <Icon name="chevron-right" size="xs" />
                  </Stack>
                </Stack>
              </Button>
            ))}
          </Stack>
        </StatTile>
      </Grid>
      <Card column>
        <CardHeader
          compact
          divider
          title="Runs with bundle attached"
          action={
            <Text size="caption" color="muted">
              {hourly ? 'Hourly · UTC' : 'Daily · UTC'}
            </Text>
          }
        />
        <CardContent padded compact grow>
          <Stack gap="snug">
            <ChartContainer config={config} height={128}>
              <BarChart
                data={points}
                margin={{ left: 0, right: 4, top: 5, bottom: 0 }}
                barCategoryGap="18%"
              >
                <CartesianGrid
                  vertical={false}
                  stroke="var(--color-border-subtle)"
                  strokeDasharray="3 3"
                />
                <XAxis
                  dataKey="label"
                  minTickGap={28}
                  fontSize={11}
                  tickLine={false}
                  axisLine={false}
                  height={22}
                  tick={{ fill: 'var(--color-muted)' }}
                />
                <YAxis
                  allowDecimals={false}
                  tickCount={Math.min(5, Math.max(...points.map((p) => p.attached)) + 1)}
                  tickFormatter={fmt}
                  tickLine={false}
                  axisLine={false}
                  fontSize={11}
                  width={42}
                  tick={{ fill: 'var(--color-muted)' }}
                />
                <Tooltip content={<ChartTooltipContent formatter={(v) => fmt(Number(v))} />} />
                <Bar
                  dataKey="used"
                  stackId="runs"
                  fill={config.used.color}
                  isAnimationActive={false}
                />
                <Bar
                  dataKey="other"
                  stackId="runs"
                  fill={config.other.color}
                  radius={[2, 2, 0, 0]}
                  isAnimationActive={false}
                />
              </BarChart>
            </ChartContainer>
            <Stack direction="horizontal" gap="comfortable" justify="center">
              {Object.values(config).map((item) => (
                <Stack key={item.label} direction="horizontal" gap="snug" align="center">
                  <Stack
                    style={{ width: 8, height: 8, borderRadius: '50%', background: item.color }}
                  />
                  <Text size="caption" color="muted">
                    {item.label}
                  </Text>
                </Stack>
              ))}
            </Stack>
          </Stack>
        </CardContent>
      </Card>
    </Grid>
  );
}
const views = ['Skills', 'Agents'].map((value) => ({ label: value, value }));

type Metric = 'name' | 'used' | 'rate' | 'calls';
const defaultOrder = { key: 'rate' as Metric, ascending: false };

export function BundleUsage({
  load,
  runHref,
}: {
  load: UsageLoader<HistoryQuery, UsageWindow>;
  runHref?: RunHref;
}) {
  const [period, setPeriod] = useState<Period>('30d');
  const [showAll, setShowAll] = useState(false);
  const [view, setView] = useState('Skills');
  const [order, setOrder] = useState(defaultOrder);
  const [filters, setFilters] = useState(initialHistory);
  const history = useRef<HTMLDivElement>(null);
  const { data, status, pending, retry } = useUsage(load, period, filters);
  const columns: { key: Metric; label: string }[] = [
    { key: 'name', label: view === 'Skills' ? 'Skill' : 'Agent' },
    { key: 'used', label: view === 'Skills' ? 'Runs using skill' : 'Runs using bundle' },
    { key: 'rate', label: 'Usage rate' },
    { key: 'calls', label: 'Invocations' },
  ];
  const rows = (data ? (view === 'Skills' ? data.skills : data.agents) : []).toSorted((a, b) => {
    const { key, ascending } = order;
    const delta =
      key === 'name'
        ? a.name.localeCompare(b.name)
        : key === 'rate'
          ? usageRate(a.used, a.attached) - usageRate(b.used, b.attached)
          : a[key] - b[key];
    return (ascending ? delta : -delta) || a.name.localeCompare(b.name);
  });
  const toggleLabel = showAll ? 'Show fewer' : 'Show all ' + rows.length;

  function updateHistory(change: Partial<HistoryQuery>) {
    setFilters((previous) => ({ ...previous, page: 0, ...change }));
  }
  function openHistory(selection: Partial<RunFilters>) {
    updateHistory({ agents: [], skills: [], invocations: [], query: '', ...selection });
    history.current?.focus({ preventScroll: true });
    history.current?.scrollIntoView({ block: 'start' });
  }
  if (status === 403)
    return (
      <EmptyState
        icon="lock"
        title="Bundle usage is restricted"
        description="Ask your administrator for access to usage metrics and run history."
      />
    );
  return (
    <Stack gap="comfortable">
      <Stack direction="horizontal" align="center" justify="between" wrap>
        {data?.buckets.length ? (
          <Text size="supporting" color="muted">
            {date(data.buckets[0]!.at) === date(data.buckets.at(-1)!.at)
              ? date(data.buckets[0]!.at)
              : date(data.buckets[0]!.at) + ' – ' + date(data.buckets.at(-1)!.at)}
          </Text>
        ) : (
          <Stack style={{ width: 120 }}>{status === null && <Skeleton size="xs" />}</Stack>
        )}
        <SegmentedControl
          aria-label="Period"
          value={period}
          options={PERIOD_OPTIONS}
          onChange={(v) => {
            setPeriod(v as Period);
            setFilters(initialHistory);
          }}
        />
      </Stack>
      {!data ? (
        status === null ? (
          <BundleUsageSkeleton view={view} />
        ) : (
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
        )
      ) : !data.total.attached ? (
        <Card>
          <CardHeader
            title="No runs with this bundle attached"
            description="Try a longer date range."
          />
        </Card>
      ) : (
        <>
          <Summary
            data={data}
            period={period}
            inspect={(mode) => openHistory({ invocations: [mode] })}
          />
          <Card>
            <CardHeader
              compact
              title={view === 'Skills' ? 'Skills in this bundle' : 'Agents with this bundle'}
              action={
                <Stack direction="horizontal" align="center" gap="snug">
                  {rows.length > previewRows && (
                    <Button
                      size="sm"
                      variant="ghost"
                      aria-expanded={showAll}
                      aria-label={toggleLabel + ' ' + view.toLowerCase()}
                      onClick={() => setShowAll(!showAll)}
                    >
                      {toggleLabel}
                      <Icon name={showAll ? 'chevron-up' : 'chevron-down'} size="xs" />
                    </Button>
                  )}
                  <SegmentedControl
                    aria-label="View"
                    options={views}
                    value={view}
                    onChange={(v) => {
                      setView(v);
                      setOrder(defaultOrder);
                      setShowAll(false);
                    }}
                  />
                </Stack>
              }
            />
            <TableRoot>
              <Table aria-label="Bundle usage">
                <TableHeader>
                  <TableRow>
                    {columns.map(({ key, label }) => (
                      <TableColumnHeader
                        key={key}
                        align={key === 'name' || key === 'rate' ? 'left' : 'right'}
                        sortDir={order.key === key ? (order.ascending ? 'asc' : 'desc') : null}
                        onSort={() =>
                          setOrder({
                            key,
                            ascending: order.key === key ? !order.ascending : key === 'name',
                          })
                        }
                      >
                        {label}
                      </TableColumnHeader>
                    ))}
                    <TableHead />
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {(showAll ? rows : rows.slice(0, previewRows)).map((r) => (
                    <TableRow key={r.key}>
                      <TableCell>
                        <Text
                          size="supporting"
                          title={r.name}
                          truncate
                          style={{ maxWidth: 'min(17vw, 22rem)' }}
                        >
                          {r.name}
                        </Text>
                      </TableCell>
                      <TableCell align="right">
                        {fmt(r.used)} of {fmt(r.attached)}
                      </TableCell>
                      <TableCell style={{ width: '23%' }}>
                        <Stack direction="horizontal" align="center" gap="snug">
                          <Stack grow>
                            <Progress
                              label={r.name + ' usage rate'}
                              max={r.attached || 1}
                              value={r.used}
                              size="sm"
                            />
                          </Stack>
                          <Text tabular size="supporting">
                            {formatRate(r.used, r.attached)}
                          </Text>
                        </Stack>
                      </TableCell>
                      <TableCell align="right">{fmt(r.calls)}</TableCell>
                      <TableCell align="right">
                        <Button
                          variant="ghost"
                          size="sm"
                          aria-label={'View runs for ' + r.name}
                          onClick={() =>
                            openHistory(
                              view === 'Skills' ? { skills: [r.key] } : { agents: [r.key] },
                            )
                          }
                        >
                          View runs
                        </Button>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </TableRoot>
          </Card>
          <Stack ref={history} tabIndex={-1}>
            <RunHistory
              data={data}
              filters={filters}
              pending={pending}
              retry={status === null ? undefined : retry}
              runHref={runHref}
              onChange={updateHistory}
              onPage={(page) => {
                updateHistory({ page });
                history.current?.scrollIntoView({ block: 'start' });
              }}
            />
          </Stack>
        </>
      )}
    </Stack>
  );
}
