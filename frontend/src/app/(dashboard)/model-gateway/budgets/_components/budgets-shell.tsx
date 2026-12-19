/** @tier 3 — budgets-page-scoped. Promote to src/components/ if a second feature needs this. */
'use client';

import {
  Alert,
  EmptyState,
  Icon,
  Stack,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  Text,
} from '@runkora/hades';
import { GrantsPagination, type GrantPage } from '@runkora/components/grants-pagination';
import type { Grant, RoleEntry } from '../../../policy/_types/api';
import type { BudgetPrincipalsView, PrincipalIdentity } from '../../_types';
import { BudgetPrincipalsTab } from './budget-principals-tab';
import { BudgetRolesTab } from './budget-roles-tab';
import { BudgetGrantsTab } from './budget-grants-tab';

interface BudgetsShellProps {
  principals: BudgetPrincipalsView | null;
  roles: RoleEntry[];
  grants: Grant[];
  grantPage?: GrantPage;
  openGrants?: boolean;
  identities: Record<string, PrincipalIdentity>;
  initialError: string | null;
  /** Why the roles or grants could not be read; shown in that tab instead of an empty table. */
  rolesError?: string | null;
  grantsError?: string | null;
  /** The tenant budget is declared on the tenant's resource. */
  capDeclared?: boolean;
}

export function BudgetsShell({
  principals,
  roles,
  grants,
  grantPage,
  openGrants,
  identities,
  initialError,
  rolesError = null,
  grantsError = null,
  capDeclared = false,
}: BudgetsShellProps) {
  return (
    <Stack gap="comfortable">
      {initialError && (
        <Alert variant="error">
          <Icon name="triangle-alert" color="status-error" />
          <Text size="caption" color="status-error">
            {initialError}
          </Text>
        </Alert>
      )}

      <Tabs defaultValue={openGrants ? 'grants' : 'principals'}>
        <TabsList>
          <TabsTrigger value="principals">Principals</TabsTrigger>
          <TabsTrigger value="roles">Role Budgets</TabsTrigger>
          <TabsTrigger value="grants">Grant Budgets</TabsTrigger>
        </TabsList>

        <TabsContent value="principals">
          <BudgetPrincipalsTab principals={principals} capDeclared={capDeclared} />
        </TabsContent>

        <TabsContent value="roles">
          {rolesError ? (
            <EmptyState icon="lock" title="Role budgets unavailable" description={rolesError} />
          ) : (
            <BudgetRolesTab roles={roles} />
          )}
        </TabsContent>

        <TabsContent value="grants">
          {grantsError ? (
            <EmptyState icon="lock" title="Grant budgets unavailable" description={grantsError} />
          ) : (
            <Stack gap="comfortable">
              {grantPage && grants.length > 0 && grantPage.total > grantPage.limit && (
                <Text size="caption" color="muted">
                  Search and sorting apply to this page of grants.
                </Text>
              )}
              {grantPage && grantPage.page > 1 && grants.length === 0 ? (
                <Text size="supporting" color="muted">
                  This page of grants is no longer available.
                </Text>
              ) : (
                <BudgetGrantsTab grants={grants} identities={identities} />
              )}
              {grantPage && <GrantsPagination {...grantPage} parameter="grantPage" />}
            </Stack>
          )}
        </TabsContent>
      </Tabs>
    </Stack>
  );
}
