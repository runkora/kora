'use client';
/** @tier 3 — Contextual links for reviewing access in Settings. */

import Link from 'next/link';
import { Anchor, Button, Icon } from '@runkora/hades';
import { APP_ROUTES } from '@runkora/lib/routing';
import { useHasScope } from './permissions-provider';

const COLLECTIONS = { key: 'pats', role: 'roles', grant: 'grants' } as const;

interface EventHistoryLinkProps {
  kind: keyof typeof COLLECTIONS | 'principal';
  id: string;
  /** A compact action in a table or card. Name the resource in its accessible label. */
  iconLabel?: string;
}

export function EventHistoryLink({ kind, id, iconLabel }: EventHistoryLinkProps) {
  const canRead = useHasScope('events:read');
  if (!canRead || !id.trim()) return null;

  // The principal filter matches the actor. Resource searches match subject substrings.
  const params = new URLSearchParams(
    kind === 'principal'
      ? { principal: id }
      : { tab: kind === 'key' ? 'identity' : 'policy', q: COLLECTIONS[kind] + '/' + id },
  );
  const href = APP_ROUTES.events + '?' + params;
  return iconLabel ? (
    <Button asChild variant="ghost" size="icon-sm">
      <Link href={href} prefetch={false} title={iconLabel} aria-label={iconLabel}>
        <Icon name="activity" size="2xs" />
      </Link>
    </Button>
  ) : (
    <Anchor asChild size="sm">
      <Link href={href} prefetch={false}>
        {kind === 'principal' ? 'View activity' : 'Find events'}
      </Link>
    </Anchor>
  );
}
