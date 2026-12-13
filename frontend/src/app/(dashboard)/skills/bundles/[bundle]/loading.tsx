import { Card, CardContent, CardHeader, Skeleton, Stack } from '@runkora/hades';

/** Mirrors the bundle page: the title, the skills table and the Agents card. */
export default function BundleLoading() {
  return (
    <Stack gap="relaxed" role="status" aria-label="Loading the bundle">
      <Stack gap="snug">
        <Skeleton shape="line" width="third" size="lg" />
        <Skeleton shape="line" width="half" size="sm" />
      </Stack>
      <Stack direction="horizontal" align="start" gap="relaxed">
        <Stack grow minWidth="none">
          <Skeleton shape="block" width="full" size="xl" />
        </Stack>
        <Stack minWidth="detail-panel" maxWidth="detail-panel">
          <Card column>
            <CardHeader>
              <Skeleton shape="line" width="third" size="sm" />
            </CardHeader>
            <CardContent>
              <Stack gap="snug">
                {[0, 1].map((i) => (
                  <Skeleton key={i} shape="line" width="three-quarters" size="sm" />
                ))}
              </Stack>
            </CardContent>
          </Card>
        </Stack>
      </Stack>
    </Stack>
  );
}
