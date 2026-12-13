'use client';

/** @tier 3 — skills-scoped. The catalog of every Marketplace as a searchable, paged table with Add on each row.
 * The skills already in the bundle leave the table; the wizard lists them above it. */

import { useMemo } from 'react';
import { Button, Callout, DataTable, Icon, Skeleton, Stack, Text } from '@runkora/hades';
import type { DataTableColumn } from '@runkora/hades';
import type { Marketplace, SkillSummary } from '@runkora/shared/api';
import { MarketplaceFailures } from './load-error-alert';
import { useSkillPicker } from '../_hooks/use-skill-picker';
import { PAGE_SIZE, skillKey } from '../_types';
import { MarketplaceBadge } from './bundle-skill-row';

function columns(
  repository: (slug: string) => string,
  onAdd: (skill: SkillSummary) => void,
): DataTableColumn<SkillSummary>[] {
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
      gridWidth: '8.5rem',
      locked: true,
      cell: (s) => (
        <Stack direction="horizontal" minWidth="none">
          <MarketplaceBadge repository={repository(s.marketplace)} />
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

interface Props {
  marketplaces: Marketplace[];
  /** Keys of the skills in the bundle, left out of the table. */
  taken: string[];
  onAdd: (skill: SkillSummary) => void;
}

export function SkillPicker({ marketplaces, taken, onAdd }: Props) {
  const picker = useSkillPicker();
  const cols = useMemo(() => {
    const names = new Map(marketplaces.map((m) => [m.slug, m.repository]));
    return columns((slug) => names.get(slug) ?? slug, onAdd);
  }, [marketplaces, onAdd]);

  if (picker.error) {
    return (
      <Callout variant="error">
        <Stack direction="horizontal" align="center" justify="between" gap="cozy">
          <Text size="caption">The skill catalog could not be loaded.</Text>
          <Button variant="outline" size="xs" onClick={picker.retry}>
            <Icon name="refresh-cw" size="xs" />
            Try again
          </Button>
        </Stack>
      </Callout>
    );
  }
  return (
    <>
      <MarketplaceFailures
        failures={picker.failures}
        marketplaces={marketplaces}
        retry={picker.retry}
      />
      <DataTable
        data={picker.skills.filter((s) => !taken.includes(skillKey(s)))}
        columns={cols}
        getRowKey={skillKey}
        bodyState={
          picker.loading ? (
            <Stack gap="snug" padding="comfortable" role="status" aria-label="Loading skills">
              {Array.from({ length: 3 }, (_, i) => (
                <Skeleton key={i} shape="line" width="full" />
              ))}
            </Stack>
          ) : undefined
        }
        emptyMessage={
          picker.failures.length
            ? 'No other skills are available.'
            : !marketplaces.length
              ? 'No skills are available. Add a Marketplace first.'
              : picker.skills.length < picker.total
                ? 'Every skill on this page is in the bundle.'
                : 'Every skill is in the bundle.'
        }
        filteredEmptyMessage="No skills match."
        searchQuery={picker.query}
        onSearchChange={picker.setQuery}
        searchPlaceholder="Search skills"
        noun="skills"
        columnToggle={false}
        pagination={{
          pageSizeOptions: [PAGE_SIZE],
          defaultPageSize: PAGE_SIZE,
          hasMore: picker.skills.length < picker.total,
          onLoadMore: picker.loadMore,
          loadingMore: picker.loadingMore,
        }}
      />
    </>
  );
}
