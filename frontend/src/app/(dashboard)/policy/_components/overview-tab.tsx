import {
  Alert,
  Badge,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  Heading,
  Separator,
  Stack,
  Text,
  Icon,
} from '@runkora/hades';
import { fmtDateTime } from '@runkora/utils';
import type { StatsResponse, TenantBundleStatus } from '../_types';

const BUNDLE_BADGE = {
  current: { variant: 'healthy', label: 'Bundles Current' },
  failing: { variant: 'degraded', label: 'Bundle Failing' },
  denied: { variant: 'error', label: 'Bundle Denied' },
  stale: { variant: 'degraded', label: 'Bundle Stale' },
  unknown: { variant: 'degraded', label: 'Bundle Status Unknown' },
  none: { variant: 'outline', label: 'No Bundles' },
} as const;

const PROBLEM_STATES = ['denied', 'failing', 'stale'] as const;

function bundleBadge(status: string) {
  if (status === 'current') return BUNDLE_BADGE.current;
  return BUNDLE_BADGE[PROBLEM_STATES.find((state) => state === status) ?? 'unknown'];
}

/** Only report healthy when every listed tenant reports current. */
function bundleHeader(tenants: TenantBundleStatus[]) {
  if (!tenants.length) return BUNDLE_BADGE.none;
  if (tenants.every((t) => t.status === 'current')) return BUNDLE_BADGE.current;
  const worst = PROBLEM_STATES.find((state) => tenants.some((t) => t.status === state));
  return BUNDLE_BADGE[worst ?? 'unknown'];
}

export function OverviewTab({ stats }: { stats: StatsResponse | null }) {
  if (!stats) {
    return (
      <Stack gap="comfortable">
        <Heading variant="title">Bundle status</Heading>
        <Alert variant="error">
          <Icon name="triangle-alert" color="status-error" />
          <Text size="caption" color="status-error">
            Unable to load bundle status. Try again later.
          </Text>
        </Alert>
      </Stack>
    );
  }

  const header = bundleHeader(stats.bundles.tenants);

  return (
    <Stack direction="vertical" gap="comfortable">
      {/* Page header */}
      <Stack gap="snug">
        <Stack direction="horizontal" align="center" gap="snug">
          <Heading variant="title">Bundle status</Heading>
          <Badge variant={header.variant} dot size="sm">
            {header.label}
          </Badge>
        </Stack>
        <Text size="supporting" color="muted">
          Check when the policy service last compiled each bundle. Enforcement points pick up
          changes on their next poll.
        </Text>
      </Stack>

      {/* Bundle Status */}
      <Card column>
        <CardHeader compact icon={<Icon name="file-check" />}>
          <CardTitle>Policy bundles</CardTitle>
        </CardHeader>
        <CardContent>
          <Stack gap="snug">
            <Text size="caption" color="muted">
              OPA policy bundles compiled per tenant. Bundles are rebuilt on every grant, role, or
              route change, and every few seconds. A failing tenant keeps its last good bundle. A
              denied bundle refuses every request from the tenant until its rebuild succeeds.
            </Text>
            {stats.bundles.tenants.length > 0 ? (
              <>
                <Separator />
                {stats.bundles.tenants.map((tenant) => (
                  <Stack
                    key={tenant.tenant_id}
                    direction="horizontal"
                    align="center"
                    justify="between"
                  >
                    <Text size="caption" mono>
                      {tenant.tenant_id}
                    </Text>
                    <Stack direction="horizontal" align="center" gap="snug">
                      <Text size="caption" color="subtle">
                        {tenant.last_compiled_at ? fmtDateTime(tenant.last_compiled_at) : 'never'}
                      </Text>
                      <Badge variant={bundleBadge(tenant.status).variant} size="sm">
                        {tenant.status}
                      </Badge>
                    </Stack>
                  </Stack>
                ))}
              </>
            ) : (
              <>
                <Separator />
                <Text size="caption" color="subtle">
                  No bundles compiled yet.
                </Text>
              </>
            )}
          </Stack>
        </CardContent>
      </Card>
    </Stack>
  );
}
