# App-level shared components

This document is the authoritative index of Tier 2 app-shared components: components that are kora-domain-aware, used by two or more distinct dashboard features, but not generic enough for Hades. All components import from `@runkora/components`.

Before writing any UI boilerplate, check this list. If a component already covers the need, use it. If it almost covers the need, extend it via props rather than creating a new file.

---

## StatTile

**Import:** `import { StatTile } from '@runkora/components'`

**When to use:** Show a dashboard metric with a breakdown, its reporting period and one related figure. The Agents and Skills pages use these tiles.

```tsx
interface StatTileProps {
  label: string;
  icon?: IconName;
  value: string;
  segments?: { label: string; value: number; text?: string }[];
  children?: React.ReactNode;
  period: string;
  trailing: string;
}
```

Pass a formatted `value`. The optional `icon` overrides the default for the metric. New labels default to the activity icon.

Each entry in `segments` supplies a label and a numeric value for the proportional bar. Set `text` for a formatted count in the legend. Pass children to replace the bar and legend with a chart or controls.

```tsx
<StatTile
  label="Completed runs"
  value="936"
  segments={[
    { label: 'completed', value: 936 },
    { label: 'failed', value: 64 },
  ]}
  period="Last 7 days"
  trailing="93.6% success"
/>
```

---

## StatusBadge

**Import:** `import { StatusBadge } from '@runkora/components'`

**When to use:** Any place a resource's health/lifecycle state needs to be shown as a labelled badge with a status dot.

```tsx
type KoraStatus = 'healthy' | 'degraded' | 'error' | 'idle' | 'pending' | 'unknown';

interface StatusBadgeProps {
  status: KoraStatus;
  label?: string; // override auto-capitalised default
}
```

```tsx
<StatusBadge status="healthy" />
<StatusBadge status="degraded" label="Bundle stale" />
```

---

## PermissionComposer and AccessReview

Import `PermissionComposer`, `AccessReview`, `permissionGroups` and `resolvePermissions` from `@runkora/components`.

Use these together in the API key, direct grant and role wizards. Group the available scope options with `permissionGroups`. Pass the explicit selection and the result of `resolvePermissions` to the composer. Recompute that preview on every change and use it again in `AccessReview`. Save only explicit selections. Policy resolves the required permissions when saving.

Use `PermissionPreview` from `@runkora/components` for role and direct grant cards and table cells. Pass the stored scopes, vocabulary and integration directory. Only roles have a description. The scope count opens a searchable breakdown, including any scope missing from the current vocabulary. The popover supplies the hover gutter. Its header and each row supply their own inset, so keep the list wrapper unpadded.

Use `ScopeChipList` for a compact read-only list of raw scope names in a table.

## ScopeChipList, ScopeChip and scopeColumnFilter

**Import:** `import { ScopeChip, ScopeChipList, scopeColumnFilter } from '@runkora/components'`

**When to use:** Any place a kora scope string is shown. `ScopeChip` is one highlighted scope (truncating, with the full scope as its tooltip). `ScopeChipList` shows a list of them, collapsing the surplus into a "+N more" button that opens an overlay with every scope. `scopeColumnFilter` builds the searchable multi-select column filter for a scope column.

```tsx
interface ScopeChipListProps {
  scopes: readonly string[];
  max?: number; // chips shown before "+N more"; default 3
  maxRows?: number; // instead of a count: as many as fit in this many rows
}

// In a DataTable column:
{ id: 'scopes', header: 'Scopes', wrap: true, filter: scopeColumnFilter(rows, (r) => r.scopes),
  cell: (r) => <ScopeChipList scopes={r.scopes} maxRows={2} /> }
```

See [table-layout.md](../golden-paths/table-layout.md) for the sizing rules around these.

---

## ClampedList

**Import:** `import { ClampedList } from '@runkora/components'`

**When to use:** A list in a cell that shows as many items as fit in `maxRows` rows, with the rest behind a "+N more" overlay. It is the layer under `ScopeChipList`: give it `items`, `getKey`, `renderItem` and a `noun` for the trigger's accessible name. Anything that follows the table layout golden path for a collection column can render through it.

```tsx
<ClampedList
  items={row.connectors}
  getKey={(c) => c.connection}
  renderItem={(c) => (
    <TruncatingBadge label={c.connection} variant="outline" textColor="foreground" />
  )}
  noun="connectors"
  maxRows={2}
/>
```

---

## PrincipalBadge

**Import:** `import { PrincipalBadge } from '@runkora/components'`

**When to use:** Anywhere a principal's type (agent, human, PAT, service) is shown. One colour per type, so the type reads the same on every page. In a table give it its own column rather than placing it beside the name.

```tsx
{ id: 'type', header: 'Type', cell: (g) => <PrincipalBadge type={g.principal_type} /> }
```

---

## useClampedRows

**Import:** `import { useClampedRows } from '@runkora/components'`

**When to use:** A wrapping list in a cell that should show as many items as fit in a fixed number of rows, then a "+N more" trigger. It is a hook, so the caller owns the markup: render every item, then a trigger element marked `data-clamp-trigger` with no children. The hook hides what does not fit and writes the trigger's text. See `ScopeChipList` and the connections `UsedByList` for both usages.

---

## ViewToggle

**Import:** `import { ViewToggle } from '@runkora/components'`

**When to use:** Any result list that the user can show as cards or as a list. It renders two icon buttons in a Hades `ButtonGroup` and sets `aria-pressed` on the active button. The policy Grants and Roles tabs, the Agents page, the Integrations page's MCP servers tab and the Skills overview use it.

```tsx
interface ViewToggleProps {
  viewMode: 'cards' | 'list';
  onToggle: (mode: 'cards' | 'list') => void;
}
```

```tsx
<ViewToggle viewMode={viewMode} onToggle={setViewMode} />
```

---

## RUN_STATE_DISPLAY

`RUN_STATE_DISPLAY` maps a run state to the status dot and label every run surface shows. A `pending` run reads Queued, `starting` reads Starting and `active` reads Running.

```tsx
import { RUN_STATE_DISPLAY } from '@runkora/components';

const dot = RUN_STATE_DISPLAY[run.state];
<StatusDot status={dot.status} role="img" aria-label={dot.label} />;
```

---

## RunStateIcon

**Import:** `import { RunStateIcon } from '@runkora/components'`

**When to use:** A run's state in a run row. It draws the state's icon in its status colour, spins while the run works, and labels it with the state from `RUN_STATE_DISPLAY`.

```tsx
<RunStateIcon state={run.state} />
```

---

## StarterMark

**Import:** `import { StarterMark } from '@runkora/components'`

**When to use:** Who started a run, in a run row. A person shows as their initials and a trigger as its kind's icon. The tooltip names the starter, and the mark is focusable so a keyboard reaches it. `row` takes any run row with `createdBy`, `createdByName` and `startedByTrigger`.

```tsx
<StarterMark row={run} />
```

---

## ProviderLogo

**Import:** `import { ACCOUNT_KIND, PROVIDER_LABEL, ProviderLogo } from '@runkora/components'`

**When to use:** The mark of the outside system an integration connects, beside the account's name. `PROVIDER_LABEL` is the provider's name and `ACCOUNT_KIND` is its noun for the account.

```tsx
<ProviderLogo provider={integration.provider} size="lg" />
```

---

## IntegrationMark

**Import:** `import { IntegrationMark, useIntegrationSummaries } from '@runkora/components'`

**When to use:** Beside a connection, MCP server or trigger source an Integration owns. It shows the provider's logo and links to the Integration's page. In a list the link reads "Integration", and its accessible name names the Integration. A detail view passes its own `label`. `useIntegrationSummaries` maps each integration name to its provider, account and connection. Read it once per page and pass the provider down.

```tsx
<IntegrationMark
  integration={row.integration}
  provider={summaries.get(row.integration)?.provider}
/>
```
