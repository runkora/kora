/** @tier 3 — skills/bundles/[bundle]-scoped. Loading state for the usage tab. */
import {
  Card,
  CardContent,
  CardFooter,
  CardHeader,
  Grid,
  Skeleton,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRoot,
  TableRow,
} from '@runkora/hades';
import { pageSize, previewRows } from '../../../_components/usage-types';

function MetricPlaceholder() {
  return (
    <Card column>
      <CardContent padded grow>
        <Stack gap="comfortable" style={{ minHeight: 117 }}>
          <Stack direction="horizontal" align="center" justify="between">
            <Skeleton size="xs" width="half" />
            <Skeleton size="xs" shape="circle" />
          </Stack>
          <Skeleton size="md" width="third" />
          <Skeleton size="xs" />
          <Skeleton size="xs" width="three-quarters" />
        </Stack>
      </CardContent>
      <CardFooter compact justify="between">
        <Skeleton size="xs" width="half" />
        <Skeleton size="xs" width="quarter" />
      </CardFooter>
    </Card>
  );
}

function TablePlaceholder({ title, history = false }: { title: string; history?: boolean }) {
  const widths = history ? [16, 19, 25, 24, 16] : [26, 21, 23, 15, 15];
  return (
    <Card>
      <CardHeader
        compact
        title={title}
        description={history ? <Skeleton size="xs" width="half" /> : undefined}
        action={
          <Stack direction="horizontal" gap="comfortable" align="center">
            {!history && (
              <Stack style={{ width: 88 }}>
                <Skeleton size="xs" />
              </Stack>
            )}
            <Stack
              justify="center"
              style={{ width: history ? 165 : 136, height: history ? 41 : 36 }}
            >
              <Skeleton size="md" shape="block" />
            </Stack>
          </Stack>
        }
      />
      <TableRoot>
        <Table aria-hidden="true">
          <TableHeader>
            <TableRow>
              {widths.map((width, i) => (
                <TableHead key={i} style={{ width: width + '%' }}>
                  <Skeleton size="xs" width="half" />
                </TableHead>
              ))}
            </TableRow>
          </TableHeader>
          <TableBody>
            {Array.from({ length: history ? pageSize : previewRows }, (_, row) => (
              <TableRow key={row}>
                {widths.map((_, col) => (
                  <TableCell key={col}>
                    <Stack
                      justify="center"
                      align={(!history && (col === 1 || col > 2)) || col === 4 ? 'end' : 'start'}
                      style={{ height: history ? 21 : 32 }}
                    >
                      <Skeleton
                        size="xs"
                        width={col === 2 ? 'full' : col === 0 && row % 2 ? 'half' : 'two-thirds'}
                      />
                    </Stack>
                  </TableCell>
                ))}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </TableRoot>
    </Card>
  );
}

export function BundleUsageSkeleton({ view }: { view: string }) {
  return (
    <Stack gap="comfortable" role="status" aria-label="Loading bundle usage">
      <Grid cols={{ base: 1, xl: 2 }} gap="comfortable">
        <Grid cols={{ base: 1, sm: 2 }} gap="comfortable">
          <MetricPlaceholder />
          <MetricPlaceholder />
        </Grid>
        <Card column>
          <CardHeader compact divider title="Runs with bundle attached" />
          <CardContent compact padded grow>
            <Stack gap="comfortable" align="center" justify="center" style={{ height: 149 }}>
              <Skeleton size="xl" shape="block" />
              <Stack direction="horizontal" justify="between" style={{ width: '100%' }}>
                {Array.from({ length: 6 }, (_, i) => (
                  <Stack key={i} style={{ width: '8%' }}>
                    <Skeleton size="xs" />
                  </Stack>
                ))}
              </Stack>
              <Skeleton size="xs" width="third" />
            </Stack>
          </CardContent>
        </Card>
      </Grid>
      <TablePlaceholder
        title={view === 'Skills' ? 'Skills in this bundle' : 'Agents with this bundle'}
      />
      <Stack gap="none">
        <TablePlaceholder title="Run history" history />

        <Stack
          direction="horizontal"
          align="center"
          justify="between"
          paddingInline="comfortable"
          style={{ height: 56 }}
        >
          <Skeleton width="quarter" size="xs" />
          <Stack style={{ width: 116 }}>
            <Skeleton size="md" shape="block" />
          </Stack>
        </Stack>
      </Stack>
    </Stack>
  );
}
