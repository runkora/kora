'use client';

/** @tier 3 — skills-scoped. The Skills page: the Catalog tab's chips, search and results, and the Bundles tab. */

import { useState, useSyncExternalStore } from 'react';
import Link from 'next/link';
import { useRouter } from 'next/navigation';
import {
  Button,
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
} from '@runkora/hades';
import { FilterChip, ViewToggle, type ViewMode } from '@runkora/components';
import { APP_ROUTES } from '@runkora/lib/routing';
import { useHasScope } from '../../_components/permissions-provider';
import { useBundlesContext } from '../_context/bundles-context';
import { useSkillsContext } from '../_context/skills-context';
import {
  BUNDLES_WRITE_SCOPE,
  MIN_SEARCH_LENGTH,
  browseQuery,
  searchLength,
  toTab,
  type SkillsTab,
} from '../_types';
import { BundleTable } from './bundle-table';
import { BundleWizard } from './bundle-wizard';
import { SkillGrid } from './skill-grid';
import { SkillList } from './skill-list';
import { SkillsPagination } from './skills-pagination';
import { SkillsResultsSkeleton } from './skills-results-skeleton';
import { LoadErrorAlert } from './load-error-alert';
import { plural } from './skill-format';

// As on the MCP servers page: phones always get cards and no toggle. The first paint, from the
// server snapshot, is the card view.
const DESKTOP_QUERY = '(min-width: 768px)';
const subscribeDesktop = (onChange: () => void) => {
  const mq = window.matchMedia(DESKTOP_QUERY);
  mq.addEventListener('change', onChange);
  return () => mq.removeEventListener('change', onChange);
};
const getDesktop = () => window.matchMedia(DESKTOP_QUERY).matches;
const getServerDesktop = () => false;

export function SkillsPage({ initialTab }: { initialTab: SkillsTab }) {
  const { marketplaces, browse } = useSkillsContext();
  const { bundles } = useBundlesContext();
  const canWrite = useHasScope(BUNDLES_WRITE_SCOPE);
  const router = useRouter();
  // Back restores the first render's props while the address holds a later tab; the address wins.
  const [tab, setTab] = useState(() =>
    typeof window === 'undefined' || window.location.pathname !== APP_ROUTES.skills.root
      ? initialTab
      : toTab(new URLSearchParams(window.location.search).get('tab')),
  );
  const [creating, setCreating] = useState(false);
  const known = !browse.marketplace || marketplaces.some((m) => m.slug === browse.marketplace);
  const counts = marketplaces.map((m) => m.skillCount);
  // Every Marketplace's skills, or null while any list is still unread.
  const allSkills = counts.every((count) => count !== null)
    ? counts.reduce<number>((sum, count) => sum + (count ?? 0), 0)
    : null;

  // The address keeps the tab, and the Catalog's browse values, so a reload or Back returns here.
  const selectTab = (next: SkillsTab) => {
    setTab(next);
    window.history.replaceState(
      null,
      '',
      next === 'bundles'
        ? APP_ROUTES.skills.bundles
        : `${APP_ROUTES.skills.root}${browseQuery(browse)}`,
    );
  };
  const newBundle = (
    <Button size="sm" onClick={() => setCreating(true)}>
      <Icon name="plus" size="xs" />
      New bundle
    </Button>
  );

  return (
    <Stack gap="comfortable">
      <PageSectionHeader
        title="Skills"
        action={tab === 'bundles' && canWrite && bundles.length > 0 ? newBundle : undefined}
      />
      <Tabs value={tab} onValueChange={(v) => selectTab(v as SkillsTab)}>
        <TabsList>
          <TabsTrigger value="catalog">Catalog</TabsTrigger>
          <TabsTrigger value="bundles">Bundles</TabsTrigger>
        </TabsList>
        <TabsContent value="catalog">
          <Stack gap="comfortable">
            {marketplaces.length === 0 ? (
              <NoMarketplaces />
            ) : !known ? (
              <EmptyState
                icon="box"
                title="Marketplace not found"
                description="No Marketplace matches this address."
                action={
                  <Button asChild variant="outline" size="sm">
                    <Link href={APP_ROUTES.skills.root}>Show all skills</Link>
                  </Button>
                }
              />
            ) : (
              <Browse allSkills={allSkills} />
            )}
          </Stack>
        </TabsContent>
        <TabsContent value="bundles">
          <BundleTable newBundle={canWrite ? newBundle : undefined} />
        </TabsContent>
      </Tabs>
      {creating && (
        <BundleWizard
          marketplaces={marketplaces}
          onClose={() => setCreating(false)}
          onSaved={(b) => router.push(APP_ROUTES.skills.bundle(b.slug))}
        />
      )}
    </Stack>
  );
}

function Browse({ allSkills }: { allSkills: number | null }) {
  const { marketplaces, browse, skills, total, status, error, favourites, selectChip, retry } =
    useSkillsContext();
  const [preferredView, setView] = useState<ViewMode>('cards');
  const isDesktop = useSyncExternalStore(subscribeDesktop, getDesktop, getServerDesktop);
  const view: ViewMode = isDesktop ? preferredView : 'cards';
  const toggle = <ViewToggle viewMode={view} onToggle={setView} />;
  const chips = [
    {
      key: 'all',
      label: 'All',
      count: allSkills,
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
  // The search row and the table stay while a search matches nothing, to let it change.
  const searchable = total > 0 || !!browse.search;

  return (
    <>
      <Stack direction="horizontal" align="center" justify="between" gap="snug">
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
        <Stack shrink noWrap>
          <Text size="caption" color="subtle">
            {plural(total, 'skill')}
          </Text>
        </Stack>
      </Stack>

      <Failures />

      {error ? (
        <LoadErrorAlert error={error} onRetry={retry} />
      ) : status === 'loading' && skills.length === 0 ? (
        <SkillsResultsSkeleton />
      ) : !searchable ? (
        <NoSkills />
      ) : view === 'list' ? (
        <Stack gap="comfortable">
          <SkillList toolbarActions={toggle} />
          {total > 0 && <SkillsPagination />}
        </Stack>
      ) : (
        <>
          <SearchRow toggle={isDesktop && toggle} />
          {total === 0 ? (
            <NoMatches />
          ) : (
            <Stack gap="comfortable">
              <SkillGrid />
              <SkillsPagination />
            </Stack>
          )}
        </>
      )}
    </>
  );
}

function SearchRow({ toggle }: { toggle: React.ReactNode }) {
  const { searchText, setSearchText } = useSkillsContext();
  const typed = searchLength(searchText);

  return (
    <Stack gap="tight">
      <Stack direction="horizontal" align="center" justify="between" gap="snug">
        <Stack asChild grow maxWidth="compact">
          <Input
            placeholder="Search skills…"
            aria-label="Search skills"
            value={searchText}
            onChange={(event) => setSearchText(event.target.value)}
          />
        </Stack>
        {toggle}
      </Stack>
      {typed > 0 && typed < MIN_SEARCH_LENGTH && (
        <Text size="caption" color="subtle">
          Type at least {MIN_SEARCH_LENGTH} characters to search.
        </Text>
      )}
    </Stack>
  );
}

/** An all-Marketplaces page leaves out a Marketplace it could not read, and says so here. */
function Failures() {
  const { failures, marketplaces, retry } = useSkillsContext();
  const repository = (slug: string) => marketplaces.find((m) => m.slug === slug)?.repository;

  return failures.map((failure) => (
    <LoadErrorAlert
      key={failure.marketplace}
      error={{
        status: 502,
        message: `${repository(failure.marketplace) ?? failure.marketplace}: ${failure.message}`,
      }}
      onRetry={retry}
    />
  ));
}

/** The Marketplace list is empty, or could not load; a retry reloads the page. */
function NoMarketplaces() {
  const { error } = useSkillsContext();

  if (error) return <LoadErrorAlert error={error} />;
  return (
    <EmptyState
      icon="box"
      title="No Marketplaces available"
      description="No Marketplace sources are configured."
    />
  );
}

function NoSkills() {
  const { browse } = useSkillsContext();
  return browse.favourites ? (
    <EmptyState
      icon="heart"
      title="No favourite skills"
      description="Select the heart on a skill to keep it here."
    />
  ) : (
    <EmptyState
      icon="box"
      title={browse.marketplace ? 'No skills in this Marketplace' : 'No skills yet'}
      description={
        browse.marketplace
          ? 'This Marketplace has no skills that you can view.'
          : 'Your Marketplaces have no skills that you can view.'
      }
    />
  );
}

function NoMatches() {
  const { clearSearch } = useSkillsContext();
  return (
    <EmptyState
      icon="search"
      title="No skills match your search"
      description="Try a broader search, or clear the search."
      action={
        <Button variant="outline" size="sm" onClick={clearSearch}>
          Clear search
        </Button>
      }
    />
  );
}
