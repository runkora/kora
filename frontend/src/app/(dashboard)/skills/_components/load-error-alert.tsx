'use client';

/** @tier 3 — skills-scoped. A failed load with its reason and a retry, on the overview and the skill page. */

import { useTransition } from 'react';
import { useRouter } from 'next/navigation';
import { Alert, Button, Icon, Stack, Text } from '@runkora/hades';
import type { SkillsOverview, SkillsLoadError } from '../_types';

interface LoadErrorAlertProps {
  error: SkillsLoadError;
  /** Defaults to re-rendering the page on the server. */
  onRetry?: () => void;
  /** A retry from `onRetry` is in flight. */
  retrying?: boolean;
}

export function LoadErrorAlert({ error, onRetry, retrying }: LoadErrorAlertProps) {
  const router = useRouter();
  const [pending, startRetry] = useTransition();

  return (
    <Alert variant="error">
      <Icon name="triangle-alert" color="status-error" />
      <Stack grow>
        {error.status === 502 && (
          <Text size="caption" weight="heavy" color="status-error">
            This Marketplace is unavailable.
          </Text>
        )}
        <Text size="caption" color="status-error">
          {error.message}
        </Text>
      </Stack>
      <Button
        variant="outline"
        size="xs"
        disabled={pending || retrying}
        onClick={onRetry ?? (() => startRetry(() => router.refresh()))}
      >
        {pending || retrying ? 'Trying again…' : 'Try again'}
      </Button>
    </Alert>
  );
}

/** An all-Marketplaces page leaves out a Marketplace it could not read, and says so here. */
export function MarketplaceFailures({
  failures,
  marketplaces,
  retry,
}: Pick<SkillsOverview, 'failures' | 'marketplaces'> & { retry: () => void }) {
  const repository = (slug: string) => marketplaces.find((m) => m.slug === slug)?.repository;

  return failures.map((failure) => (
    <LoadErrorAlert
      key={failure.marketplace}
      error={{
        status: 502,
        message: `${repository(failure.marketplace) ?? failure.marketplace}: ${failure.message}`,
      }}
      onRetry={retry}
    />
  ));
}
