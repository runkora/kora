import { Card, CardContent, Skeleton, Stack } from '@runkora/hades';

/** Stands in for the heading and the limit rows while the usage loads. */
export default function LimitsLoading() {
  return (
    <Stack gap="comfortable">
      <Stack gap="tight">
        <Skeleton shape="line" width="quarter" size="lg" />
        <Skeleton shape="line" width="half" size="xs" />
      </Stack>
      <Card column>
        <CardContent padded>
          <Stack gap="comfortable">
            {Array.from({ length: 3 }).map((_, i) => (
              <Skeleton key={i} shape="block" width="full" size="lg" />
            ))}
          </Stack>
        </CardContent>
      </Card>
    </Stack>
  );
}
