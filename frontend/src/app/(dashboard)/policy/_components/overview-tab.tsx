'use client';

import { useMemo } from 'react';
import {
  Alert,
  Badge,
  Progress,
  Card,
  CardContent,
  CardFooter,
  CardHeader,
  CardTitle,
  Grid,
  Heading,
  Separator,
  Stack,
  StatCard,
  Text,
  TableRoot,
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
  Icon,
} from '@runkora/hades';
import { APP_ROUTES } from '@runkora/lib/routing';
import { fmtDate, fmtDateTime } from '@runkora/utils';
import Link from 'next/link';
import type {
  Grant,
  RoleEntry,
  RouteRegistration,
  ScopeEntryWithUsage,
  StatsResponse,
  TenantBundleStatus,
} from '../_types';
import { PrincipalBadge, principalLabel, ScopeChipList } from '@runkora/components';
import { QuickLinkCard } from './quick-link-card';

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

/** The ring and its legend read best with the biggest part first. */
function largestFirst<T extends { value: number }>(items: T[]): T[] {
  return [...items].sort((a, b) => b.value - a.value);
}

interface OverviewTabProps {
  stats: StatsResponse | null;
  recentGrants: Grant[];
  roles: RoleEntry[];
  vocabulary: ScopeEntryWithUsage[];
  routes: RouteRegistration[];
}

export function OverviewTab({ stats, recentGrants, roles, vocabulary, routes }: OverviewTabProps) {
  const scopeCoverage = useMemo(() => {
    const total = vocabulary.length;
    const used = vocabulary.filter((s) => s.grant_count > 0 || s.role_count > 0).length;
    const unused = total - used;
    return { total, used, unused, pct: total > 0 ? Math.round((used / total) * 100) : 0 };
  }, [vocabulary]);

  const totalRouteCount = useMemo(() => {
    return routes.reduce((sum, reg) => sum + reg.routes.length, 0);
  }, [routes]);

  const routesByService = useMemo(
    () => largestFirst(routes.map((reg) => ({ label: reg.service, value: reg.routes.length }))),
    [routes],
  );

  if (!stats) {
    return (
      <Stack gap="comfortable">
        <Heading variant="title">Policy Engine</Heading>
        <Alert variant="error">
          <Icon name="triangle-alert" color="status-error" />
          <Text size="caption" color="status-error">
            Unable to load policy stats. The policy service may be unavailable.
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
          <Heading variant="title">Policy Engine</Heading>
          <Badge variant={header.variant} dot size="sm">
            {header.label}
          </Badge>
        </Stack>
        <Text size="supporting" color="muted">
          Manage grants, roles, and authorization policies for your tenant.
        </Text>
      </Stack>

      {/* KPI Cards */}
      <Grid cols={{ base: 1, sm: 2, lg: 4 }} gap="comfortable">
        <StatCard
          icon={<Icon name="shield-check" size="xs" />}
          label="Grants"
          value={stats.grants.total}
          footer={<Link href={APP_ROUTES.policy.grants}>View all →</Link>}
          breakdown={largestFirst(
            Object.entries(stats.grants.by_principal_type).map(([type, count]) => ({
              label: principalLabel(type),
              value: count,
            })),
          )}
        />
        <StatCard
          icon={<Icon name="user-check" size="xs" />}
          label="Roles"
          value={stats.roles.total}
          footer={<Link href={APP_ROUTES.policy.roles}>View all →</Link>}
          breakdown={largestFirst([
            { label: 'Reserved', value: stats.roles.reserved },
            { label: 'Custom', value: stats.roles.custom },
          ])}
        />
        <StatCard
          icon={<Icon name="library" size="xs" />}
          label="Vocabulary"
          value={stats.vocabulary.total}
          footer={<Link href={APP_ROUTES.policy.vocabulary}>View all →</Link>}
          breakdown={largestFirst(
            Object.entries(stats.vocabulary.by_resource_type).map(([type, count]) => ({
              label: type,
              value: count,
            })),
          )}
        />
        <StatCard
          icon={<Icon name="route" size="xs" />}
          label="Routes"
          value={totalRouteCount}
          footer={<Link href={APP_ROUTES.policy.routes}>View all →</Link>}
          breakdown={routesByService}
        />
      </Grid>

      {/* Middle row: Scope coverage + Bundle status */}
      <Grid cols={{ base: 1, lg: 2 }} gap="comfortable">
        {/* Scope coverage */}
        <Card column>
          <CardHeader compact icon={<Icon name="library" />}>
            <CardTitle>Scope Coverage</CardTitle>
          </CardHeader>
          <CardContent>
            <Stack gap="snug">
              <Text size="caption" color="muted">
                Scopes assigned to at least one grant or role vs unassigned scopes in the
                vocabulary.
              </Text>
              <Separator />
              <Stack direction="horizontal" align="center" justify="between">
                <Text size="caption" color="muted">
                  Assigned
                </Text>
                <Stack direction="horizontal" align="center" gap="snug">
                  <Text size="caption" weight="emphasis" mono tabular>
                    {scopeCoverage.used}
                  </Text>
                  <Text size="caption" color="subtle">
                    / {scopeCoverage.total}
                  </Text>
                </Stack>
              </Stack>
              <Progress
                label="Scope coverage"
                value={scopeCoverage.pct}
                max={100}
                variant="healthy"
                size="sm"
              />
              <Stack direction="horizontal" align="center" justify="between">
                <Text size="caption" color="subtle">
                  {scopeCoverage.pct}% coverage
                </Text>
                {scopeCoverage.unused > 0 && (
                  <Text size="caption" color="status-degraded">
                    {scopeCoverage.unused} unused
                  </Text>
                )}
              </Stack>
            </Stack>
          </CardContent>
          <CardFooter compact justify="end">
            <Link
              href={APP_ROUTES.policy.vocabulary}
              className="text-xs text-subtle hover:text-foreground transition-colors"
            >
              View vocabulary →
            </Link>
          </CardFooter>
        </Card>

        {/* Bundle Status */}
        <Card column>
          <CardHeader compact icon={<Icon name="file-check" />}>
            <CardTitle>Bundle Status</CardTitle>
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
      </Grid>

      {/* Recent Grants */}
      {recentGrants.length > 0 && (
        <Card column>
          <CardHeader compact icon={<Icon name="shield-check" />}>
            <CardTitle>Recent Grants</CardTitle>
          </CardHeader>
          <CardContent flush>
            <TableRoot>
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Principal</TableHead>
                    <TableHead>Type</TableHead>
                    <TableHead>Scopes</TableHead>
                    <TableHead>Created</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {recentGrants.map((grant) => (
                    <TableRow key={grant.id}>
                      <TableCell>
                        <Text size="caption" mono>
                          {grant.principal_id}
                        </Text>
                      </TableCell>
                      <TableCell>
                        <PrincipalBadge type={grant.principal_type} />
                      </TableCell>
                      <TableCell>
                        <ScopeChipList scopes={grant.scopes} />
                      </TableCell>
                      <TableCell>
                        <Text size="caption" color="subtle">
                          {fmtDate(grant.created_at)}
                        </Text>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </TableRoot>
          </CardContent>
          <CardFooter compact justify="end">
            <Link
              href={APP_ROUTES.policy.grants}
              className="text-xs text-subtle hover:text-foreground transition-colors"
            >
              View all grants →
            </Link>
          </CardFooter>
        </Card>
      )}

      {/* Role summary */}
      {roles.length > 0 && (
        <Card column>
          <CardHeader compact icon={<Icon name="user-check" />}>
            <CardTitle>Roles</CardTitle>
          </CardHeader>
          <CardContent>
            <Stack gap="snug">
              <Text size="caption" color="muted">
                OIDC role→scope mappings. Reserved roles are maintained by the platform.
              </Text>
              <Separator />
              <Stack direction="horizontal" gap="tight" wrap>
                {roles.map((role) => {
                  const isReserved = role.reserved === true;
                  return (
                    <Badge
                      key={role.id}
                      shape="pill"
                      size="lg"
                      variant={isReserved ? 'reserved' : 'elevated'}
                      mono
                    >
                      {role.role}
                      <Text size="micro" color="subtle" mono={false}>
                        {(role.scopes ?? []).length}
                      </Text>
                    </Badge>
                  );
                })}
              </Stack>
            </Stack>
          </CardContent>
          <CardFooter compact justify="end">
            <Link
              href={APP_ROUTES.policy.roles}
              className="text-xs text-subtle hover:text-foreground transition-colors"
            >
              Manage roles →
            </Link>
          </CardFooter>
        </Card>
      )}

      {/* Quick Links */}
      <Grid cols={{ base: 1, sm: 2, lg: 4 }} gap="comfortable">
        <QuickLinkCard
          icon={<Icon name="shield-check" />}
          title="Manage Grants"
          description="Create and revoke grants for people, and see what agents, triggers, and tokens hold."
          href={APP_ROUTES.policy.grants}
        />
        <QuickLinkCard
          icon={<Icon name="user-check" />}
          title="Manage Roles"
          description="Map OIDC roles to platform scopes for role-based access control."
          href={APP_ROUTES.policy.roles}
        />
        <QuickLinkCard
          icon={<Icon name="route" />}
          title="View Routes"
          description="See registered route→scope mappings across all services."
          href={APP_ROUTES.policy.routes}
        />
        <QuickLinkCard
          icon={<Icon name="flask" />}
          title="Evaluate"
          description="Look up effective scopes and dry-run policy decisions."
          href={APP_ROUTES.policy.evaluate}
        />
      </Grid>
    </Stack>
  );
}
