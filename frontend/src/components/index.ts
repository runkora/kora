export { StatTile } from './stat-tile';
export { PrincipalBadge, principalLabel } from './principal-badge';
export type { PrincipalBadgeProps, PrincipalType } from './principal-badge';

/** Maps an KoraStatus value to a labelled Badge with a status dot. */
export { StatusBadge } from './status-badge';
export type { StatusBadgeProps, KoraStatus } from './status-badge';

export { EventHistoryLink } from './event-history-link';
export { AssignmentPagination, type AssignmentPage } from './assignment-pagination';

/** Syntax-highlighted kora scope chip (resource:path:action). */
export { ScopeChip } from './scope-chip';
export type { ScopeChipProps } from './scope-chip';
export { ScopeChipList } from './scope-chip-list';
export type { ScopeChipListProps } from './scope-chip-list';
export { useClampedRows, rowIndices } from './use-clamped-rows';
export { ClampedList } from './clamped-list';
export type { ClampedListProps } from './clamped-list';
export { scopeColumnFilter } from './scope-column-filter';

export { toScopeOption, scopeOptionsFor } from './scope-option';
export type { ScopeOption } from './scope-option';
export {
  PermissionPreview,
  assignmentGroups,
  permissionMatches,
} from './permissions/permission-preview';
export { PermissionComposer } from './permissions/permission-composer';
export { AccessReview } from './permissions/permission-summary';
export { permissionGroups, resolvePermissions } from './permissions/permission-model';
export type { PermissionGroup, IntegrationInfo } from './permissions/permission-model';

/**
 * Preference-backed DataTable. Requires PreferencesProvider (dashboard-scoped).
 * Default table component for the authenticated dashboard shell.
 */
export { SmartTable } from './smart-table';
export type {
  SmartTableProps,
  DataTableColumn,
  DataTableColumnFilter,
  DataTableClientFilter,
  DataTableServerFilter,
  DataTableFilterOption,
} from './smart-table';

export { EffectiveAccessPanel } from './effective-access-panel';
export { ModelPicker } from './model-picker';

/** Per-connection action grants as collapsible tri-state cards. */
export { ConnectionCards } from './connection-cards';

/** Each run state's status dot and label. */
export { RUN_STATE_DISPLAY } from './run-state';
export type { RunStateDisplay } from './run-state';

/** Permission help in a popover or inline notice, and a link to review the scope in My access. */
export {
  PermissionHint,
  PermissionNotice,
  ReviewAccessLink,
  permissionHintText,
} from './permission-hint';
export type { PermissionHintProps } from './permission-hint';

/** Card / list layout switch for collection pages. */
export { ViewToggle } from './view-toggle';
export type { ViewToggleProps, ViewMode } from './view-toggle';

/** Pill filter button with a trailing count, for a row of filters above a card view. */
export { FilterChip } from './filter-chip';
export type { FilterChipProps } from './filter-chip';

/** The limits of a budget as switchable rows, laid out like the agent builder's Guardrails. */
export {
  BudgetLimitFields,
  EMPTY_BUDGET_LIMIT_VALUES,
  budgetFromLimitValues,
  budgetLimitProblem,
  budgetLimitValuesFrom,
  budgetLimitsAnyOn,
} from './budget-limit-fields';
export type {
  BudgetLimitFieldsProps,
  BudgetLimitMode,
  BudgetLimitValues,
  BudgetLimits,
} from './budget-limit-fields';

/** Marks items declared in the configuration repository, and pages that are read-only because of it. */
export { ManagedInGitBadge, ManagedInGitCallout, ManagedInGitNotice } from './managed-in-git';
export type {
  ManagedInGitBadgeProps,
  ManagedInGitCalloutProps,
  ManagedInGitNoticeProps,
} from './managed-in-git';

/** The Marketplace a skill comes from, as a pill. */
export { MarketplaceBadge } from './marketplace-badge';

/** The person's tenants as a pickable list, and the hook that tracks a switch starting. */
export { NO_TENANTS_MATCH, TenantList, useTenantSearch, useTenantSwitch } from './tenant-list';
export type { TenantListProps } from './tenant-list';

/** The sign-in card: brand panel, title, content and footer. */
export { AuthCardShell } from './auth-card-shell';

/** Markdown instructions in Hades text, and the line height its code blocks share with a Raw view. */
export { CODE_LINE_HEIGHT, InstructionsMarkdown } from './instructions-markdown';

/** Markdown in a card with Rendered and Raw views, Copy and a fading clamp. */
export { ClampedMarkdownCard, RawMarkdown } from './clamped-markdown-card';
export type { ClampedMarkdownCardProps } from './clamped-markdown-card';

/** Chips linking to what started a run: one per delivery, the rest behind "+N". */
export {
  PROVIDER_ICON,
  PROVIDER_NAME,
  RunSourceChips,
  sourceIcon,
  sourceKey,
  sourceOrigin,
} from './run-source-chips';
export type { RunSourceChipsProps } from './run-source-chips';

/** A run's state as one icon. */
export { RunStateIcon } from './run-state-icon';
export type { RunStateIconProps } from './run-state-icon';

/** Who started a run as one round mark: a person's initials or the trigger kind's icon. */
export { StarterMark, triggerKindIcon } from './starter-mark';
export type { StarterMarkProps, StarterMarkRun } from './starter-mark';

/** An integration provider's mark in a tile, with the provider's label and account noun. */
export { ACCOUNT_KIND, PROVIDER_LABEL, ProviderLogo } from './provider-logo';
export type { ProviderLogoProps } from './provider-logo';

/** A small link to the Integration that owns a connection, MCP server or trigger source. */
export {
  adapterProvider,
  IntegrationMark,
  isIntegrationProvider,
  readIntegrationsList,
  useIntegrationSummaries,
} from './integration-mark';
export type { IntegrationSummary } from './integration-mark';
