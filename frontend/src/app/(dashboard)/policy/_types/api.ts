// ── Policy wire types ────────────────────────────────────────────────────────
//
// Mirrors the JSON shapes returned by the policy-service (PAP) and
// policy-service authorization API (PDP). Feature-local — NOT in shared/api.ts.
// Only promote to shared when another feature module needs them.
import type { ResourceSource } from '@runkora/shared/api';

// ── Budget ───────────────────────────────────────────────────────────────────

export interface BudgetAssignment {
  /** Per-window ceiling in USD. Omitted/0 on per-run-only grant budgets. */
  limit_usd?: number;
  /** "weekly" or "monthly". */
  reset_cadence: string;
  /** Roles only: true = one shared pot for all members; false = per-member. */
  pooled?: boolean;
  /** Grants only: windowless per-run ceiling for agent runs. */
  per_run_limit_usd?: number;
}

export interface TenantBudget {
  tenant_id: string;
  limit_usd: number;
  reset_cadence: string;
  updated_at?: string;
  /** "crd" when the budget is declared on the tenant's resource. */
  source?: ResourceSource;
}

// ── Grants ───────────────────────────────────────────────────────────────────

export type PrincipalType = 'AGENT' | 'HUMAN' | 'PAT' | 'SERVICE';

export interface Grant {
  id: string;
  tenant_id: string;
  principal_type: PrincipalType;
  principal_id: string;
  scopes: string[];
  budget?: BudgetAssignment | null;
  created_at: string;
}

export interface GrantsListResponse {
  grants: Grant[];
  total: number;
  limit: number;
  offset: number;
}

export interface CreateGrantRequest {
  tenant_id?: string;
  principal_type: PrincipalType;
  principal_id: string;
  scopes: string[];
  budget?: BudgetAssignment | null;
}

// ── Roles ────────────────────────────────────────────────────────────────────

export interface RoleEntry {
  /** Older policy services may omit descriptions. */
  description?: string;
  id: string;
  tenant_id: string;
  role: string;
  scopes: string[];
  budget?: BudgetAssignment | null;
  created_at: string;
  /** Set on platform-derived roles (platform-admin and the built-in kora-* roles). */
  reserved?: boolean;
  /** Built-in role scopes no service has registered yet. */
  unregistered_scopes?: string[];
  /** "crd" when the role is declared in the configuration repository. Reserved roles omit it. */
  source?: ResourceSource;
  /** The repository that drives a declared item, if its resource names one. */
  repository?: string;
}

export interface RolesListResponse {
  roles: RoleEntry[];
}

export interface UpsertRoleRequest {
  /** Omit to preserve the stored description. An empty string clears it. */
  description?: string;
  expected_description?: string;
  create_only?: boolean;
  expected_id?: string;
  expected_scopes?: string[];
  tenant_id?: string;
  role: string;
  scopes: string[];
  budget?: BudgetAssignment | null;
}

// ── Vocabulary ───────────────────────────────────────────────────────────────

export interface ScopeEntry {
  scope: string;
  requires?: string[];
  suggests?: string[];
  requires_unavailable?: boolean;
  resource_type: string;
  path: string[];
  action: string;
  description?: string;
  created_at: string;
}

export interface ScopeEntryWithUsage extends ScopeEntry {
  grant_count: number;
  role_count: number;
}

export interface VocabularyListResponse {
  scopes: ScopeEntry[];
}

export interface VocabularyWithUsageListResponse {
  scopes: ScopeEntryWithUsage[];
}

// ── Routes ───────────────────────────────────────────────────────────────────

export interface RouteScope {
  path_prefix: string;
  method: string;
  required_scope: string;
  authenticated_only?: boolean;
}

export interface ScopeDeclaration {
  scope: string;
  resource_type: string;
  path: string[];
  action: string;
  description?: string;
}

export interface RouteRegistration {
  service: string;
  tenant_id: string;
  routes: RouteScope[];
  scopes?: ScopeDeclaration[];
  registered_at: string;
}

export interface RoutesListResponse {
  registrations: RouteRegistration[];
}

// ── Stats ────────────────────────────────────────────────────────────────────

export interface StatsResponse {
  grants: {
    total: number;
    by_principal_type: Record<PrincipalType, number>;
  };
  roles: {
    total: number;
    reserved: number;
    custom: number;
  };
  vocabulary: {
    total: number;
    by_resource_type: Record<string, number>;
  };
  routes: {
    total: number;
  };
  bundles: {
    tenants: TenantBundleStatus[];
  };
}

export interface TenantBundleStatus {
  tenant_id: string;
  /** The last successful compile. Absent for a tenant never compiled on the serving pod. */
  last_compiled_at?: string;
  /** Current, failing or denied. Older pods can report stale during a rolling upgrade. */
  status: string;
}

// ── Scopes Explain (policy-service) ──────────────────────────────────────────

export type { GrantDetail, RoleDetail, ScopesExplainResponse } from '@runkora/shared/api';

// ── Check Simulate (policy-service) ──────────────────────────────────────────

export interface CheckSimulateRequest {
  principal_type: PrincipalType;
  principal_id: string;
  roles?: string[];
  resource: {
    type: string;
    path?: string[];
    attributes?: Record<string, string>;
  };
  action: string;
}

export interface CheckResponse {
  allow: boolean;
  reason: string;
}
