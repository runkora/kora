import 'server-only';
import { POLICY_PAGE_SIZE } from '../_utils/collection-page-size';

import { writeErrorMessage } from '@runkora/lib/declarative';
import { config } from '@runkora/server/config';
import { policyAuthzFetch } from '@runkora/server/services/policy-authz-server';
import type {
  StatsResponse,
  ScopeEntry,
  GrantsListResponse,
  Grant,
  BudgetAssignment,
  TenantBudget,
  CreateGrantRequest,
  RolesListResponse,
  RoleEntry,
  UpsertRoleRequest,
  VocabularyListResponse,
  VocabularyWithUsageListResponse,
  RoutesListResponse,
  CheckSimulateRequest,
  CheckResponse,
} from '../_types/api';

// ── Shared (promoted to src/server/services/) ─────────────────────────────────

export { fetchScopesExplain } from '@runkora/server/services/policy-authz-server';

// ── Result types ─────────────────────────────────────────────────────────────

type Ok<T> = { ok: true; data: T };
type Err = { ok: false; status: number; message: string };
type Result<T> = Ok<T> | Err;

// ── Internal fetch helper ────────────────────────────────────────────────────

async function policyServiceFetch<T>(
  path: string,
  accessToken: string,
  init?: RequestInit,
): Promise<Result<T>> {
  let res: Response;
  try {
    res = await fetch(`${config.policyServiceUrl}/policy${path}`, {
      ...init,
      headers: {
        Authorization: `Bearer ${accessToken}`,
        'Content-Type': 'application/json',
        ...init?.headers,
      },
      cache: 'no-store',
      signal: AbortSignal.timeout(10_000),
    });
  } catch (err) {
    const isTimeout = err instanceof DOMException && err.name === 'TimeoutError';
    console.error('[policyServiceFetch] request failed', {
      path,
      reason: isTimeout ? 'timeout' : 'network error',
      err,
    });
    return {
      ok: false,
      status: isTimeout ? 504 : 502,
      message: isTimeout ? 'Policy service timed out' : 'Failed to reach policy service',
    };
  }

  if (!res.ok) {
    const body = await res.json().catch(() => null);
    console.error('[policyServiceFetch] non-OK response', {
      path,
      status: res.status,
      statusText: res.statusText,
    });
    return { ok: false, status: res.status, message: writeErrorMessage(res.status, body) };
  }

  // 204 No Content — successful mutation with no body.
  if (res.status === 204) {
    return { ok: true, data: undefined } as Result<T>;
  }

  try {
    const data = (await res.json()) as T;
    return { ok: true, data };
  } catch {
    console.error('[policyServiceFetch] failed to parse JSON', { path });
    return { ok: false, status: 502, message: 'Invalid response from policy service' };
  }
}

// ── Policy Service (PAP) endpoints ───────────────────────────────────────────

export async function fetchEffectiveScopes(
  accessToken: string,
): Promise<Result<{ scopes: string[]; entries?: Omit<ScopeEntry, 'created_at'>[] }>> {
  return policyServiceFetch('/effective-scopes', accessToken);
}

export async function fetchStats(
  accessToken: string,
  tenantId: string,
): Promise<Result<StatsResponse>> {
  return policyServiceFetch(`/stats?tenant_id=${encodeURIComponent(tenantId)}`, accessToken);
}

export async function fetchGrants(
  accessToken: string,
  tenantId: string,
  page = 1,
  limit = 50,
): Promise<Result<GrantsListResponse>> {
  const offset = (page - 1) * limit;
  return policyServiceFetch(
    `/grants?tenant_id=${encodeURIComponent(tenantId)}&limit=${limit}&offset=${offset}`,
    accessToken,
  );
}

// Do not present a partial collection as complete if the service repeats a
// page or the collection changes while the console is reading it.
function incompleteCollection(): Err {
  return { ok: false, status: 502, message: 'Could not load the full list. Try again.' };
}

const GRANT_PAGES_IN_FLIGHT = 4;

export async function fetchAllGrants(
  accessToken: string,
  tenantId: string,
): Promise<Result<Grant[]>> {
  // Offset pagination can drift during a write. Restart once on conflicting
  // pages only. A transport error or access denial should propagate immediately.
  for (let attempt = 0; attempt < 2; attempt++) {
    const result = await readGrantPages(accessToken, tenantId);
    if (result) return result;
  }
  return incompleteCollection();
}

async function readGrantPages(
  accessToken: string,
  tenantId: string,
): Promise<Result<Grant[]> | null> {
  const grants = new Map<string, Grant>();
  const read = (page: number) => fetchGrants(accessToken, tenantId, page, POLICY_PAGE_SIZE);
  const first = await read(1);
  if (!first.ok) return first;
  const { total } = first.data;
  if (!Number.isSafeInteger(total) || total < 0) return incompleteCollection();

  function append(data: GrantsListResponse) {
    const batch = data.grants ?? [];
    if (data.total !== total || batch.length !== Math.min(POLICY_PAGE_SIZE, total - grants.size))
      return false;
    for (const grant of batch) {
      if (grants.has(grant.id)) return false;
      grants.set(grant.id, grant);
    }
    return true;
  }
  if (!append(first.data)) return null;
  const pages = Math.ceil(total / POLICY_PAGE_SIZE);
  for (let page = 2; page <= pages; page += GRANT_PAGES_IN_FLIGHT) {
    const count = Math.min(GRANT_PAGES_IN_FLIGHT, pages - page + 1);
    const results = await Promise.all(Array.from({ length: count }, (_, i) => read(page + i)));
    for (const result of results) {
      if (!result.ok) return result;
      if (!append(result.data)) return null;
    }
  }
  return { ok: true, data: [...grants.values()] };
}

export async function createGrant(
  accessToken: string,
  body: CreateGrantRequest,
): Promise<Result<Grant>> {
  return policyServiceFetch('/grants', accessToken, {
    method: 'POST',
    body: JSON.stringify(body),
  });
}

export async function deleteGrant(accessToken: string, id: string): Promise<Result<void>> {
  return policyServiceFetch(`/grants/${encodeURIComponent(id)}`, accessToken, {
    method: 'DELETE',
  });
}

export async function updateGrantScopes(
  accessToken: string,
  id: string,
  expectedScopes: string[],
  scopes: string[],
): Promise<Result<Grant>> {
  return policyServiceFetch(`/grants/${encodeURIComponent(id)}/scopes`, accessToken, {
    method: 'PUT',
    body: JSON.stringify({ expected_scopes: expectedScopes, scopes }),
  });
}

export async function updateGrantBudget(
  accessToken: string,
  id: string,
  budget: BudgetAssignment | null,
): Promise<Result<Grant>> {
  return policyServiceFetch(`/grants/${encodeURIComponent(id)}`, accessToken, {
    method: 'PATCH',
    body: JSON.stringify({ budget }),
  });
}

export async function updateRoleBudget(
  accessToken: string,
  tenantId: string,
  role: string,
  budget: BudgetAssignment | null,
): Promise<Result<RoleEntry>> {
  return policyServiceFetch(`/roles/${encodeURIComponent(role)}/budget`, accessToken, {
    method: 'PATCH',
    body: JSON.stringify({ tenant_id: tenantId, budget }),
  });
}

export async function fetchTenantBudget(
  accessToken: string,
  tenantId: string,
): Promise<Result<TenantBudget>> {
  return policyServiceFetch(
    `/tenant-budget?tenant_id=${encodeURIComponent(tenantId)}`,
    accessToken,
  );
}

export async function upsertTenantBudget(
  accessToken: string,
  tenantId: string,
  limitUsd: number,
  resetCadence: string,
): Promise<Result<TenantBudget>> {
  return policyServiceFetch('/tenant-budget', accessToken, {
    method: 'PUT',
    body: JSON.stringify({ tenant_id: tenantId, limit_usd: limitUsd, reset_cadence: resetCadence }),
  });
}

export async function deleteTenantBudget(
  accessToken: string,
  tenantId: string,
): Promise<Result<void>> {
  return policyServiceFetch(
    `/tenant-budget?tenant_id=${encodeURIComponent(tenantId)}`,
    accessToken,
    {
      method: 'DELETE',
    },
  );
}

export async function fetchRoles(
  accessToken: string,
  tenantId: string,
): Promise<Result<RolesListResponse>> {
  const roles = new Map<string, RoleEntry>();
  for (let offset = 0; ; offset += POLICY_PAGE_SIZE) {
    const result = await policyServiceFetch<RolesListResponse>(
      `/roles?tenant_id=${encodeURIComponent(tenantId)}&limit=${POLICY_PAGE_SIZE}&offset=${offset}`,
      accessToken,
    );
    if (!result.ok) return result;
    // The service prepends reserved roles on page one outside the custom-role limit.
    let custom = 0;
    for (const role of result.data.roles ?? []) {
      if (roles.has(role.role)) return incompleteCollection();
      roles.set(role.role, role);
      if (!role.reserved) custom++;
    }
    if (custom < POLICY_PAGE_SIZE) return { ok: true, data: { roles: [...roles.values()] } };
  }
}

export async function getRole(
  accessToken: string,
  tenantId: string,
  role: string,
): Promise<Result<RoleEntry>> {
  return policyServiceFetch(
    `/roles/${encodeURIComponent(role)}?tenant_id=${encodeURIComponent(tenantId)}`,
    accessToken,
  );
}

export async function upsertRole(
  accessToken: string,
  body: UpsertRoleRequest,
): Promise<Result<RoleEntry>> {
  if (body.description !== undefined && typeof body.description !== 'string') {
    return { ok: false, status: 400, message: 'The role description must be text.' };
  }
  const result = await policyServiceFetch<RoleEntry>('/roles', accessToken, {
    method: 'PUT',
    body: JSON.stringify(body),
  });
  // Older policy services can accept the role write and silently ignore a description.
  if (
    result.ok &&
    body.description !== undefined &&
    result.data?.description !== body.description.trim()
  ) {
    return {
      ok: false,
      status: 502,
      message:
        'The policy service did not confirm the description. The role may have changed. Reload the page before trying again.',
    };
  }
  return result;
}

export async function deleteRole(
  accessToken: string,
  tenantId: string,
  role: string,
): Promise<Result<void>> {
  return policyServiceFetch(
    `/roles/${encodeURIComponent(role)}?tenant_id=${encodeURIComponent(tenantId)}`,
    accessToken,
    { method: 'DELETE' },
  );
}

// The usage-count projection omits dependency edges. Editors need the full vocabulary.
export async function fetchPermissionVocabulary(
  accessToken: string,
): Promise<Result<VocabularyListResponse>> {
  return policyServiceFetch('/vocabulary', accessToken);
}

export async function fetchVocabulary(
  accessToken: string,
  tenantId: string,
): Promise<Result<VocabularyWithUsageListResponse>> {
  return policyServiceFetch(`/vocabulary?tenant_id=${encodeURIComponent(tenantId)}`, accessToken);
}

export async function fetchRoutes(accessToken: string): Promise<Result<RoutesListResponse>> {
  return policyServiceFetch('/routes', accessToken);
}

// ── Policy authorization API (PDP) endpoints ────────────────────────────────

export async function checkSimulate(
  accessToken: string,
  body: CheckSimulateRequest,
): Promise<Result<CheckResponse>> {
  return policyAuthzFetch('/check/simulate', accessToken, {
    method: 'POST',
    body: JSON.stringify(body),
  });
}
