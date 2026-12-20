/** @tier 3 — budgets-page-scoped. Promote to src/components/ if a second feature needs this. */
'use client';

import { EmptyState, Stack, Tabs, TabsContent, TabsList, TabsTrigger } from '@runkora/hades';
import type { Grant, RoleEntry } from '../../../policy/_types/api';
import type { BudgetPrincipalsView, PrincipalIdentity } from '../../_types';
import { BudgetPrincipalsTab } from './budget-principals-tab';
import { BudgetRolesTab } from './budget-roles-tab';
import { BudgetGrantsTab } from './budget-grants-tab';

interface BudgetsShellProps {
  principals: BudgetPrincipalsView | null;
  roles: RoleEntry[];
  grants: Grant[];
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
  openGrants,
  identities,
  initialError,
  rolesError = null,
  grantsError = null,
  capDeclared = false,
}: BudgetsShellProps) {
  return (
    <Stack gap="comfortable">
      <Tabs defaultValue={openGrants ? 'grants' : 'principals'}>
        <TabsList>
          <TabsTrigger value="principals">Principals</TabsTrigger>
          <TabsTrigger value="roles">Role budgets</TabsTrigger>
          <TabsTrigger value="grants">Grant budgets</TabsTrigger>
        </TabsList>

        <TabsContent value="principals">
          {initialError ? (
            <EmptyState
              icon="triangle-alert"
              title="Budget activity unavailable"
              description={initialError}
            />
          ) : (
            <BudgetPrincipalsTab principals={principals} capDeclared={capDeclared} />
          )}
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
            <BudgetGrantsTab grants={grants} identities={identities} />
          )}
        </TabsContent>
      </Tabs>
    </Stack>
  );
}
