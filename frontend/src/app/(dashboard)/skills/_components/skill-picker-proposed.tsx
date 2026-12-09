'use client';

/** @tier 3 — skills-scoped. Proposed: the skill catalog as a searchable, paged table with an Add button per row.
 * The skills already in the bundle leave the table; the wizard lists them above it. */

import { useState } from 'react';
import { Button, Callout, DataTable, Icon, Stack, Text } from '@runkora/hades';
import type { DataTableColumn } from '@runkora/hades';
import type { SkillSummary } from '@runkora/shared/api';
import { MarketplaceBadge } from './bundle-skill-row-proposed';
import { keyOf, marketplaceName } from './skill-bundles-proposed-fixtures';

function columns(onAdd: (skill: SkillSummary) => void): DataTableColumn<SkillSummary>[] {
  return [
    {
      id: 'skill',
      header: 'Skill',
      gridWidth: 'minmax(0, 1fr)',
      minWidth: '12rem',
      locked: true,
      cell: (s) => (
        <Stack gap="none" minWidth="none">
          <Text as="span" size="supporting" truncate>
            {s.title}
          </Text>
          <Text as="span" size="caption" color="muted" truncate>
            {s.description}
          </Text>
        </Stack>
      ),
    },
    {
      id: 'marketplace',
      header: 'Marketplace',
      // The widest sample Marketplace pill, mattpocock/skills, is 115px.
      gridWidth: '7.5rem',
      locked: true,
      cell: (s) => (
        <Stack direction="horizontal">
          <MarketplaceBadge marketplace={s.marketplace} />
        </Stack>
      ),
    },
    {
      id: 'add',
      header: '',
      // As wide as the button, so it ends on the row's padding like the remove buttons above the table.
      gridWidth: '4.5rem',
      align: 'right',
      locked: true,
      cell: (s) => (
        <Button variant="outline" size="xs" onClick={() => onAdd(s)} aria-label={`Add ${s.title}`}>
          <Icon name="plus" size="xs" />
          Add
        </Button>
      ),
    },
  ];
}

const searchSkills = (s: SkillSummary, query: string) =>
  [s.title, s.name, s.description, marketplaceName(s.marketplace)].some((v) =>
    v.toLowerCase().includes(query.toLowerCase()),
  );

interface Props {
  catalog: SkillSummary[];
  /** Keys of the skills in the bundle, left out of the table. */
  taken: string[];
  onAdd: (skill: SkillSummary) => void;
  initialQuery?: string;
  pageSize?: number;
  /** Set when the catalog could not be loaded; the picker then offers a retry. */
  onRetry?: () => void;
}

export function SkillPicker({
  catalog,
  taken,
  onAdd,
  initialQuery = '',
  pageSize = 8,
  onRetry,
}: Props) {
  const [query, setQuery] = useState(initialQuery);
  if (onRetry) {
    return (
      <Callout variant="error">
        <Stack direction="horizontal" align="center" justify="between" gap="cozy">
          <Text size="caption">The skill catalog could not be loaded.</Text>
          <Button variant="outline" size="xs" onClick={onRetry}>
            <Icon name="refresh-cw" size="xs" />
            Try again
          </Button>
        </Stack>
      </Callout>
    );
  }
  return (
    <DataTable
      data={catalog.filter((s) => !taken.includes(keyOf(s)))}
      columns={columns(onAdd)}
      getRowKey={keyOf}
      emptyMessage={
        catalog.length
          ? 'Every skill is in the bundle.'
          : 'No skills are available. Add a Marketplace first.'
      }
      filteredEmptyMessage="No skills match."
      searchFn={searchSkills}
      searchQuery={query}
      onSearchChange={setQuery}
      searchPlaceholder="Search skills"
      noun="skills"
      columnToggle={false}
      pagination={{ pageSizeOptions: [pageSize], defaultPageSize: pageSize }}
    />
  );
}
