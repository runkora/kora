import { Skeleton, Stack } from '@runkora/hades';

/** Stands in for the page while the server reads the connections and MCP servers. */
export default function IntegrationsLoading() {
  return (
    <Stack gap="comfortable">
      <Stack gap="tight">
        <Skeleton shape="line" width="quarter" size="lg" />
        <Skeleton shape="line" width="half" size="xs" />
      </Stack>
      <Skeleton shape="line" width="third" size="md" />
      <Skeleton shape="block" width="full" size="xl" />
    </Stack>
  );
}
