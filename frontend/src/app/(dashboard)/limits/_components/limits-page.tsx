/**
 * @tier 3 — limits-scoped. The Limits page: each count limit the tenant sets with its use, a
 * bar, a level badge and the time of the last count. Read only; an install operator sets the
 * limits on the KoraTenant.
 */

import {
  Alert,
  Badge,
  Card,
  CardContent,
  EmptyState,
  Heading,
  Icon,
  Progress,
  Stack,
  Text,
} from '@runkora/hades';
import type { TenantLimitUsageRaw } from '@runkora/shared/api';
import { fmtDateTime } from '@runkora/utils/format';
import { toLimitRows } from '../_types';
import type { LimitLevel, LimitRow } from '../_types';

/** The status token and the words for each level. 50 and 80 warn, 100 is the limit itself. */
const LEVEL_STYLE: Record<
  LimitLevel,
  { variant: 'healthy' | 'pending' | 'degraded' | 'error'; text: string }
> = {
  0: { variant: 'healthy', text: 'Below 50%' },
  50: { variant: 'pending', text: '50% used' },
  80: { variant: 'degraded', text: '80% used' },
  100: { variant: 'error', text: 'At limit' },
};

export interface LimitsPageProps {
  /** The usage map from the API, or null when it did not load. */
  usage: Record<string, TenantLimitUsageRaw> | null;
  /** A sentence for a load that failed. */
  error: string | null;
}

function LimitCard({ row }: { row: LimitRow }) {
  const style = LEVEL_STYLE[row.level];
  return (
    <Stack gap="snug" role="listitem" aria-label={row.label}>
      <Stack direction="horizontal" align="center" justify="between" gap="cozy">
        <Stack gap="none">
          <Text weight="emphasis">{row.label}</Text>
          {row.description !== '' && (
            <Text size="caption" color="muted">
              {row.description}
            </Text>
          )}
        </Stack>
        <Stack direction="horizontal" align="center" gap="cozy">
          <Text mono>
            {row.used} / {row.limit}
          </Text>
          <Badge variant={style.variant} shape="pill" dot>
            {style.text}
          </Badge>
        </Stack>
      </Stack>
      <Progress label={`${row.label} use`} value={row.percent} variant={style.variant} />
      <Text size="caption" color="subtle">
        Updated {fmtDateTime(row.updatedAt)}
      </Text>
    </Stack>
  );
}

export function LimitsPage({ usage, error }: LimitsPageProps) {
  const rows = usage === null ? [] : toLimitRows(usage);

  return (
    <Stack gap="comfortable">
      <Stack gap="tight" maxWidth="prose">
        <Heading variant="section">Limits</Heading>
        <Text size="supporting" color="muted">
          What the tenant uses of each limit it has. An install operator sets limits on the
          KoraTenant. The counts can lag by up to 15 seconds, and a refused create is the exact
          check.
        </Text>
      </Stack>

      {error !== null && (
        <Alert variant="error" role="alert">
          <Icon name="alert-circle" size="sm" />
          <Text size="caption">{error}</Text>
        </Alert>
      )}

      {error === null && rows.length === 0 && (
        <EmptyState
          icon="gauge"
          title="No limits"
          description="No limits are set for this tenant."
        />
      )}

      {rows.length > 0 && (
        <Card column>
          <CardContent padded>
            <Stack gap="relaxed" role="list" aria-label="Tenant limits">
              {rows.map((row) => (
                <LimitCard key={row.name} row={row} />
              ))}
            </Stack>
          </CardContent>
        </Card>
      )}
    </Stack>
  );
}
