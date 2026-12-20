'use client';

/** @tier 2 — page through access assignments in Settings and Model Gateway budgets. */
import { useSearchParams } from 'next/navigation';
import { Button, Stack, Text } from '@runkora/hades';

export interface AssignmentPage {
  page: number;
  limit: number;
  total: number;
}

// Pages are already available locally. Preserve shareable URLs and browser
// history without requesting the complete assignment list again on every click.
export function useAssignmentPage(parameter: 'page' | 'grantPage') {
  const value = Number(useSearchParams().get(parameter));
  return Number.isSafeInteger(value) && value > 0 ? value : 1;
}

export function AssignmentPagination({
  page,
  limit,
  total,
  parameter = 'page',
  noun = 'grants',
  onPageChange,
}: AssignmentPage & {
  noun?: 'grants' | 'roles';
  parameter?: 'page' | 'grantPage';
  onPageChange?: ((page: number) => void) | undefined;
}) {
  const go = (target: number, control: HTMLButtonElement) => {
    if (onPageChange) onPageChange(target);
    else {
      const url = new URL(window.location.href);
      url.searchParams.set(parameter, String(target));
      window.history.pushState(null, '', url);
    }
    const main = control.closest('main');
    if (main) main.scrollTop = 0;
  };
  const totalPages = Math.max(1, Math.ceil(total / limit));
  if (totalPages === 1 && page === 1) return null;
  if (page > totalPages)
    return (
      <Button variant="outline" size="sm" onClick={(event) => go(1, event.currentTarget)}>
        Back to first page
      </Button>
    );
  const start = (page - 1) * limit + 1;
  const end = Math.min(page * limit, total);

  return (
    <Stack direction="horizontal" align="center" justify="between" wrap gap="snug">
      <Text size="caption" color="subtle">
        {start}–{end} of {total} {noun}
      </Text>
      <Stack direction="horizontal" gap="snug">
        <Button
          variant="outline"
          size="sm"
          disabled={page <= 1}
          onClick={(event) => go(page - 1, event.currentTarget)}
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
          onClick={(event) => go(page + 1, event.currentTarget)}
        >
          Next
        </Button>
      </Stack>
    </Stack>
  );
}
