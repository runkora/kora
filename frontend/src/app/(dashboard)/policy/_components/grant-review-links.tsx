'use client';
/** @tier 3 — Contextual links for reviewing access in Settings. */

import Link from 'next/link';
import { Anchor, Stack } from '@runkora/hades';
import { APP_ROUTES } from '@runkora/lib/routing';
import { EventHistoryLink } from '../../_components/event-history-link';
import { useHasScope } from '../../_components/permissions-provider';
import type { Grant } from '../_types';

export function GrantReviewLinks({ grant }: { grant: Grant }) {
  const canRead = useHasScope('platform:grants:read');
  const params = new URLSearchParams({
    principal_type: grant.principal_type,
    principal_id: grant.principal_id,
  });
  if (grant.scopes.length === 1) params.set('scope', grant.scopes[0]!);
  return (
    <Stack direction="horizontal" align="center" gap="comfortable" wrap>
      {canRead && grant.principal_type !== 'PAT' && (
        <Anchor asChild size="sm">
          <Link href={APP_ROUTES.policy.evaluate + '?' + params} prefetch={false}>
            Check access
          </Link>
        </Anchor>
      )}
      <EventHistoryLink kind="grant" id={grant.id} />
    </Stack>
  );
}
