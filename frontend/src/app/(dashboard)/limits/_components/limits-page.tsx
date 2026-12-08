/**
 * @tier 3 — limits-scoped. The Limits page: each counted limit the tenant sets with its use, a
 * bar, a level badge and the time of the last count, then the request rate and the sandbox size
 * cap as configured values with no bar or badge. Read only; an install operator sets the limits
 * on the KoraTenant.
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
import type { TenantConfiguredLimitsRaw, TenantLimitUsageRaw } from '@runkora/shared/api';
import { fmtDateTime } from '@runkora/utils/format';
import { toConfiguredRows, toLimitRows } from '../_types';
import type { ConfiguredRow, LimitLevel, LimitRow } from '../_types';

/**
 * The status token and the words for each level. A level is the highest threshold that use has
 * reached, not the use itself, so 9 of 10 reads "At least 80% used" and the bar shows 90%.
 * 50 and 80 warn, 100 is the limit itself.
 */
const LEVEL_STYLE: Record<
  LimitLevel,
  { variant: 'healthy' | 'pending' | 'degraded' | 'error'; text: string }
> = {
  0: { variant: 'healthy', text: 'Below 50%' },
  50: { variant: 'pending', text: 'At least 50% used' },
  80: { variant: 'degraded', text: 'At least 80% used' },
  100: { variant: 'error', text: 'At limit' },
};

export interface LimitsPageProps {
  /** The usage map from the API, or null when it did not load. */
  usage: Record<string, TenantLimitUsageRaw> | null;
  /** The request rate and the sandbox size cap the tenant sets. Empty when it sets neither. */
  configured: TenantConfiguredLimitsRaw;
  /** A sentence for a load that failed. */
  error: string | null;
}

function ConfiguredLimit({ row }: { row: ConfiguredRow }) {
  return (
    <Stack
      direction="horizontal"
      align="center"
      justify="between"
      gap="cozy"
      role="listitem"
      aria-label={row.label}
    >
      <Stack gap="none">
        <Text weight="emphasis">{row.label}</Text>
        <Text size="caption" color="muted">
          {row.description}
        </Text>
      </Stack>
      <Text mono>{row.value}</Text>
    </Stack>
  );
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

export function LimitsPage({ usage, configured, error }: LimitsPageProps) {
  const rows = usage === null ? [] : toLimitRows(usage);
  const configuredRows = toConfiguredRows(configured);

  return (
    <Stack gap="comfortable">
      <Stack gap="tight" maxWidth="prose">
        <Heading variant="section">Limits</Heading>
        <Text size="supporting" color="muted">
          What the tenant uses of each limit it has. An install operator sets limits on the
          KoraTenant. The counts are a snapshot, refreshed every 30 seconds while the page is open,
          and they can lag by up to 15 seconds. A refused create is the exact check.
        </Text>
      </Stack>

      {error !== null && (
        <Alert variant="error" role="alert">
          <Icon name="alert-circle" size="sm" />
          <Text size="caption">{error}</Text>
        </Alert>
      )}

      {error === null && rows.length === 0 && configuredRows.length === 0 && (
        <EmptyState
          icon="gauge"
          title="No usage to show"
          description="Usage is not reported for this tenant yet. A count appears after the first report, and the request rate and sandbox size cap show here when the tenant sets them."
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

      {configuredRows.length > 0 && (
        <Stack gap="cozy">
          <Stack gap="tight" maxWidth="prose">
            <Heading variant="section">Configured values</Heading>
            <Text size="supporting" color="muted">
              These have no running total, so each shows its value and no use.
            </Text>
          </Stack>
          <Card column>
            <CardContent padded>
              <Stack gap="relaxed" role="list" aria-label="Configured limits">
                {configuredRows.map((row) => (
                  <ConfiguredLimit key={row.name} row={row} />
                ))}
              </Stack>
            </CardContent>
          </Card>
        </Stack>
      )}
    </Stack>
  );
}
