'use client';

/** @tier 3 — A failed policy read must never look like an empty collection. */
import { useTransition } from 'react';
import { useRouter } from 'next/navigation';
import { Alert, Button, Icon, Stack, Text } from '@runkora/hades';

export function PolicyLoadError({ message }: { message: string }) {
  const router = useRouter();
  const [pending, startTransition] = useTransition();
  return (
    <Alert variant="error">
      <Icon name="triangle-alert" color="status-error" />
      <Stack direction="horizontal" align="center" justify="between" gap="snug" grow wrap>
        <Text size="caption" color="status-error">
          {message}
        </Text>
        <Button
          size="sm"
          variant="outline"
          disabled={pending}
          onClick={() => startTransition(() => router.refresh())}
        >
          {pending ? 'Retrying…' : 'Retry'}
        </Button>
      </Stack>
    </Alert>
  );
}
