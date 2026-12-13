'use client';

/** @tier 3 — skills-scoped. Proposed: the Skills page with Catalog and Bundles tabs, and the New bundle wizard. */

import { useState } from 'react';
import { useRouter } from 'next/navigation';
import {
  Button,
  DataTable,
  EmptyState,
  Icon,
  Input,
  PageSectionHeader,
  Stack,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  Text,
  TruncatingBadge,
} from '@runkora/hades';
import type { DataTableColumn } from '@runkora/hades';
import { ClampedList, FilterChip, ViewToggle, type ViewMode } from '@runkora/components';
import { relativeTime } from '@runkora/lib/relative-time';
import type { SkillSummary } from '@runkora/shared/api';
import { SkillsProvider, useSkillsContext } from '../_context/skills-context';
import type { SkillsOverview } from '../_types';
import { NewBundleWizard } from './new-bundle-wizard-proposed';
import type { NewBundleDraft } from './new-bundle-wizard-proposed';
import { keyOf } from './skill-bundles-proposed-fixtures';
import type { BundleSkill, SkillBundle } from './skill-bundles-proposed-fixtures';
import { SkillGrid } from './skill-grid';
import { SkillList } from './skill-list';
import { SkillsPagination } from './skills-pagination';

/** The Marketplace and Favourites chips, each with its skill count. */
function CatalogChips() {
  const { marketplaces, browse, favourites, selectChip } = useSkillsContext();
  const all = marketplaces.reduce((sum, m) => sum + (m.skillCount ?? 0), 0);
  const chips = [
    {
      key: 'all',
      label: 'All',
      count: all,
      active: !browse.favourites && !browse.marketplace,
      select: () => selectChip(''),
    },
    ...marketplaces.map((m) => ({
      key: m.slug,
      label: m.repository,
      count: m.skillCount,
      active: !browse.favourites && browse.marketplace === m.slug,
      select: () => selectChip(m.slug),
    })),
    {
      key: 'favourites',
      label: 'Favourites',
      count: favourites.size,
      active: browse.favourites,
      select: () => selectChip(null),
    },
  ];
  return (
    <Stack direction="horizontal" align="center" gap="snug" wrap>
      {chips.map((chip) => (
        <FilterChip
          key={chip.key}
          label={chip.label}
          count={chip.count}
          active={chip.active}
          onClick={chip.select}
        />
      ))}
    </Stack>
  );
}

/** Cards by default; the toggle switches to the table, which carries the search and toggle in its toolbar. */
function Catalog({ initialView }: { initialView: ViewMode }) {
  const { searchText, setSearchText } = useSkillsContext();
  const [view, setView] = useState(initialView);
  const toggle = <ViewToggle viewMode={view} onToggle={setView} />;
  if (view === 'list') {
    return (
      <Stack gap="comfortable">
        <CatalogChips />
        <SkillList toolbarActions={toggle} />
        <SkillsPagination />
      </Stack>
    );
  }
  // The chips on their own row and the search with the toggle below, as on the shipped Skills page.
  return (
    <Stack gap="comfortable">
      <CatalogChips />
      <Stack direction="horizontal" align="center" justify="between" gap="snug">
        <Stack asChild grow maxWidth="compact">
          <Input
            placeholder="Search skills"
            aria-label="Search skills"
            value={searchText}
            onChange={(event) => setSearchText(event.target.value)}
          />
        </Stack>
        {toggle}
      </Stack>
      <SkillGrid />
      <SkillsPagination />
    </Stack>
  );
}

/** As many skills as fit on one line, whole, then "+N more", as the Connections table lists its agents. */
function SkillChipList({ skills }: { skills: BundleSkill[] }) {
  return (
    <ClampedList
      items={skills}
      getKey={keyOf}
      renderItem={(s) => (
        <TruncatingBadge label={s.skill.title} variant="outline" textColor="foreground" />
      )}
      noun="skills"
      maxRows={1}
    />
  );
}

function bundleColumns(open: (b: SkillBundle) => void): DataTableColumn<SkillBundle>[] {
  return [
    {
      id: 'name',
      header: 'Bundle',
      gridWidth: 'minmax(0, 1fr)',
      minWidth: '10rem',
      locked: true,
      sortable: true,
      sortAccessor: (b) => b.name,
      cell: (b) => (
        <Stack gap="none" minWidth="none">
          <Stack direction="horizontal" align="center" gap="snug" minWidth="none">
            <Text as="span" size="supporting" weight="emphasis" truncate>
              {b.name}
            </Text>
            {b.declared && (
              <Icon name="git-branch" size="2xs" color="subtle" label="Managed in git" />
            )}
          </Stack>
          <Text as="span" size="caption" color="muted" truncate>
            {b.description}
          </Text>
        </Stack>
      ),
    },
    {
      id: 'skills',
      header: 'Skills',
      // The skills take the larger share so whole chips fit; the description truncates first.
      gridWidth: 'minmax(0, 1.6fr)',
      minWidth: '16rem',
      locked: true,
      cell: (b) => <SkillChipList skills={b.skills} />,
    },
    {
      id: 'agents',
      header: 'Agents',
      gridWidth: '6rem',
      align: 'right',
      sortable: true,
      sortAccessor: (b) => b.agents.length,
      cell: (b) => (
        <Text as="span" size="supporting" tabular color={b.agents.length ? 'foreground' : 'subtle'}>
          {b.agents.length}
        </Text>
      ),
    },
    {
      id: 'updated',
      header: 'Updated',
      gridWidth: '7rem',
      align: 'right',
      cell: (b) => (
        <Text as="span" size="caption" color="muted" tabular>
          {relativeTime(b.updatedAt)}
        </Text>
      ),
    },
    {
      id: 'open',
      header: '',
      pinEnd: true,
      locked: true,
      gridWidth: '3rem',
      cell: (b) => (
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={`Open ${b.name}`}
          onClick={(event) => {
            event.stopPropagation();
            open(b);
          }}
        >
          <Icon name="chevron-right" size="2xs" />
        </Button>
      ),
    },
  ];
}

function BundleTable({ bundles, onNew }: { bundles: SkillBundle[]; onNew: () => void }) {
  const router = useRouter();
  const open = (b: SkillBundle) => router.push(`/skills/bundles/${b.slug}`);
  if (!bundles.length)
    return (
      <EmptyState
        icon="library"
        title="No bundles"
        description="Group skills into a bundle, then assign it to agents."
        action={
          <Button size="sm" onClick={onNew}>
            <Icon name="plus" size="xs" />
            New bundle
          </Button>
        }
      />
    );
  return (
    <DataTable
      data={bundles}
      columns={bundleColumns(open)}
      getRowKey={(b) => b.slug}
      onRowClick={open}
      rowLabel={(b) => `Open ${b.name}`}
      searchFn={(b, q) =>
        [b.name, b.description, ...b.skills.map((s) => s.skill.title)].some((v) =>
          v.toLowerCase().includes(q.toLowerCase()),
        )
      }
      searchPlaceholder="Search bundles"
      noun="bundles"
      columnToggle={false}
      defaultSortId="name"
    />
  );
}

interface Props {
  initialOverview: SkillsOverview;
  bundles: SkillBundle[];
  catalog: SkillSummary[];
  initialTab?: 'catalog' | 'bundles';
  /** The catalog's first view. */
  initialView?: ViewMode;
  /** Opens the New bundle wizard at this point. */
  newBundle?: NewBundleDraft;
}

export function SkillsPageProposed({
  initialOverview,
  bundles,
  catalog,
  initialTab = 'bundles',
  initialView = 'cards',
  newBundle,
}: Props) {
  const [tab, setTab] = useState(initialTab);
  const [creating, setCreating] = useState(!!newBundle);
  return (
    <SkillsProvider initialData={initialOverview} initialError={null}>
      <Stack gap="comfortable">
        <PageSectionHeader
          title="Skills"
          action={
            tab === 'bundles' && bundles.length > 0 ? (
              <Button size="sm" onClick={() => setCreating(true)}>
                <Icon name="plus" size="xs" />
                New bundle
              </Button>
            ) : undefined
          }
        />
        <Tabs value={tab} onValueChange={(v) => setTab(v as typeof tab)}>
          <TabsList>
            <TabsTrigger value="catalog">Catalog</TabsTrigger>
            <TabsTrigger value="bundles">Bundles</TabsTrigger>
          </TabsList>
          <TabsContent value="catalog">
            <Catalog initialView={initialView} />
          </TabsContent>
          <TabsContent value="bundles">
            <BundleTable bundles={bundles} onNew={() => setCreating(true)} />
          </TabsContent>
        </Tabs>
      </Stack>
      {creating && (
        <NewBundleWizard catalog={catalog} draft={newBundle} onClose={() => setCreating(false)} />
      )}
    </SkillsProvider>
  );
}
