import { Skeleton, Stack } from '@runkora/hades';

/** The person's header, then the linked accounts, permissions and API keys tables. */
export default function ProfileLoading() {
  return (
    <Stack gap="comfortable">
      <Stack direction="horizontal" align="center" gap="cozy">
        <Skeleton shape="circle" size="lg" />
        <Stack gap="tight" grow>
          <Skeleton shape="line" width="quarter" size="lg" />
          <Skeleton shape="line" width="third" size="xs" />
        </Stack>
      </Stack>
      <Skeleton shape="block" width="full" size="xl" />
      <Skeleton shape="block" width="full" size="xl" />
      <Skeleton shape="block" width="full" size="xl" />
    </Stack>
  );
}
