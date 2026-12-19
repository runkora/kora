import { Skeleton, Stack } from '@runkora/hades';

export default function ApiKeysLoading() {
  return (
    <Stack gap="comfortable">
      <Skeleton shape="line" width="quarter" size="lg" />
      <Skeleton shape="line" width="third" size="xs" />
      <Skeleton shape="block" width="full" size="xl" />
    </Stack>
  );
}
