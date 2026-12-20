'use client';

/** @tier 2 — page through grants in Settings and Model Gateway budgets. */
import { useRouter } from 'next/navigation';
import { Button, Stack, Text } from '@runkora/hades';

export interface GrantPage {
  page: number;
  limit: number;
  total: number;
}

export function GrantsPagination({
  page,
  limit,
  total,
  parameter = 'page',
}: GrantPage & { parameter?: 'page' | 'grantPage' }) {
  const router = useRouter();
  const totalPages = Math.max(1, Math.ceil(total / limit));
  if (totalPages === 1 && page === 1) return null;
  if (page > totalPages)
    return (
      <Button variant="outline" size="sm" onClick={() => router.push(`?${parameter}=1`)}>
        Back to first page
      </Button>
    );
  const start = (page - 1) * limit + 1;
  const end = Math.min(page * limit, total);

  return (
    <Stack direction="horizontal" align="center" justify="between" wrap gap="snug">
      <Text size="caption" color="subtle">
        {start}–{end} of {total} grants
      </Text>
      <Stack direction="horizontal" gap="snug">
        <Button
          variant="outline"
          size="sm"
          disabled={page <= 1}
          onClick={() => router.push(`?${parameter}=${page - 1}`)}
        >
          Previous
        </Button>
        <Stack align="center" paddingInline="snug">
          <Text size="caption" color="muted">
            Page {page} of {totalPages}
          </Text>
        </Stack>
        <Button
          variant="outline"
          size="sm"
          disabled={page >= totalPages}
          onClick={() => router.push(`?${parameter}=${page + 1}`)}
        >
          Next
        </Button>
      </Stack>
    </Stack>
  );
}
