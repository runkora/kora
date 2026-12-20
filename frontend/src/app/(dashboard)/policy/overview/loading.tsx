import { Card, CardContent, CardHeader, CardTitle, Skeleton, Stack } from '@runkora/hades';

export default function PolicyOverviewLoading() {
  return (
    <Stack gap="comfortable">
      <Stack gap="snug">
        <Skeleton shape="line" width="quarter" size="lg" />
        <Skeleton shape="line" width="half" size="xs" />
      </Stack>
      <Card column>
        <CardHeader compact>
          <CardTitle>
            <Skeleton shape="line" width="quarter" size="xs" />
          </CardTitle>
        </CardHeader>
        <CardContent>
          <Stack gap="snug">
            {Array.from({ length: 3 }).map((_, i) => (
              <Skeleton key={i} shape="line" width="full" size="sm" />
            ))}
          </Stack>
        </CardContent>
      </Card>
    </Stack>
  );
}
