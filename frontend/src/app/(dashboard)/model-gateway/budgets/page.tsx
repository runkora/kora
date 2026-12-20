// RSC — fetches per-principal budget status, roles, grants, and the tenant
// user list (for principal display names) server-side.
// Budget writes use platform:budgets:write. Grant and role lists load independently.

import { getSession, isSessionValid } from '@runkora/server/session';
import { isDeclared } from '@runkora/lib/declarative';
import { loadErrorMessage } from '@runkora/lib/load-error';
import { fetchBudgetPrincipalsFromGateway } from '../_services/budgets-server';
import { fetchAllTenantUsers } from '@runkora/server/services/tokens-server';
import { fetchRoles, fetchGrants, fetchTenantBudget } from '../../policy/_services/policy-server';
import type { BudgetPrincipalsView, PrincipalIdentity } from '../_types';
import { BudgetsShell } from './_components/budgets-shell';

const GRANT_LIMIT = 500;

export default async function BudgetsPage({
  searchParams,
}: {
  searchParams: Promise<{ grantPage?: string }>;
}) {
  const session = await getSession();

  if (!isSessionValid(session)) {
    return (
      <BudgetsShell
        principals={null}
        roles={[]}
        grants={[]}
        identities={{}}
        initialError="Session expired. Please sign in again."
      />
    );
  }

  const { grantPage } = await searchParams;
  const requested = Number(grantPage);
  const page =
    Number.isSafeInteger(requested * GRANT_LIMIT) && Number.isInteger(requested) && requested > 0
      ? requested
      : 1;
  const [principalsResult, rolesResult, grantsResult, usersResult, tenantBudgetResult] =
    await Promise.all([
      fetchBudgetPrincipalsFromGateway(session.accessToken),
      fetchRoles(session.accessToken, session.tenantId),
      fetchGrants(session.accessToken, session.tenantId, page, GRANT_LIMIT),
      fetchAllTenantUsers(session.accessToken),
      fetchTenantBudget(session.accessToken, session.tenantId),
    ]);

  // Identity attribution: principal_id → {email, display_name}, same pattern
  // as the analytics principals BFF route. Best-effort — name resolution
  // failing must not take down the budgets page.
  const identities: Record<string, PrincipalIdentity> = {};
  if (usersResult.ok) {
    for (const u of usersResult.users) {
      identities[u.id] = { email: u.email ?? null, display_name: u.display_name ?? null };
    }
  }

  const principals: BudgetPrincipalsView | null = principalsResult.ok
    ? {
        period: principalsResult.data.period,
        tenant_cap: principalsResult.data.tenant_cap,
        data: principalsResult.data.data.map((row) => ({
          ...row,
          email: identities[row.principal_id]?.email ?? null,
          display_name: identities[row.principal_id]?.display_name ?? null,
        })),
      }
    : null;

  return (
    <BudgetsShell
      principals={principals}
      roles={rolesResult.ok ? (rolesResult.data.roles ?? []) : []}
      grants={grantsResult.ok ? (grantsResult.data.grants ?? []) : []}
      grantPage={
        grantsResult.ok ? { page, limit: GRANT_LIMIT, total: grantsResult.data.total } : undefined
      }
      openGrants={grantPage !== undefined}
      identities={identities}
      initialError={principalsResult.ok ? null : principalsResult.message}
      rolesError={rolesResult.ok ? null : loadErrorMessage(rolesResult.status, 'roles')}
      grantsError={grantsResult.ok ? null : loadErrorMessage(grantsResult.status, 'grants')}
      capDeclared={tenantBudgetResult.ok && isDeclared(tenantBudgetResult.data)}
    />
  );
}
