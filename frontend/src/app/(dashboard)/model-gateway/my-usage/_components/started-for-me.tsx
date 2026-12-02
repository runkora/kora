'use client';

/**
 * @tier 3 — my-usage-scoped. How many runs an integration's trigger started for me in the
 * period: runs whose sender was matched to me, counted from the run list.
 */

import Link from 'next/link';
import { useEffect, useState } from 'react';
import { Button, Card, CardContent, Icon, Stack, Text } from '@runkora/hades';
import { ApiRoute, APP_ROUTES } from '@runkora/lib/routing';
import type { AnalyticsDays } from '../../_types';

/** The most runs one read counts; more reads as this many and over. */
const STARTED_FOR_ME_LIMIT = 200;

/** The Mine chip: every run I started, a superset of the integration-started runs counted here. */
const MY_RUNS = `${APP_ROUTES.runs}?quick=mine`;

type Count =
  { days: AnalyticsDays; runs: number; more: boolean } | { days: AnalyticsDays; failed: true };

export function StartedForMe({ days }: { days: AnalyticsDays }) {
  const [count, setCount] = useState<Count | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    const after = new Date(Date.now() - days * 86_400_000).toISOString();
    const query = new URLSearchParams({
      started_by_user: 'me',
      created_after: after,
      limit: String(STARTED_FOR_ME_LIMIT),
    });
    void fetch(`${ApiRoute.runs.list()}?${query.toString()}`, {
      cache: 'no-store',
      signal: controller.signal,
    })
      .then(async (res) => {
        if (!res.ok) throw new Error(res.statusText);
        const body = (await res.json()) as { data?: unknown[]; next_cursor?: string | null };
        setCount({ days, runs: body.data?.length ?? 0, more: Boolean(body.next_cursor) });
      })
      .catch(() => {
        if (!controller.signal.aborted) setCount({ days, failed: true });
      });
    return () => controller.abort();
  }, [days]);

  const current = count?.days === days ? count : null;
  const figure =
    current === null
      ? '…'
      : 'failed' in current
        ? 'Unavailable'
        : `${current.runs.toLocaleString()}${current.more ? '+' : ''}`;

  return (
    <Card>
      <CardContent padded compact>
        <Stack direction="horizontal" align="center" justify="between" gap="comfortable">
          <Stack direction="horizontal" align="center" gap="cozy">
            <Icon name="zap" size="sm" color="muted" label="" />
            <Stack gap="none">
              <Text size="supporting" color="muted">
                Runs started by you, last {days} days
              </Text>
              <Text size="supporting" weight="emphasis" mono tabular>
                {figure}
              </Text>
            </Stack>
          </Stack>
          <Button asChild variant="ghost" size="sm">
            <Link href={MY_RUNS}>
              View all my runs
              <Icon name="chevron-right" size="2xs" />
            </Link>
          </Button>
        </Stack>
      </CardContent>
    </Card>
  );
}
