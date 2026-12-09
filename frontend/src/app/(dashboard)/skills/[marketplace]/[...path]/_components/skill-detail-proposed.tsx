'use client';

/** @tier 3 — skills/[marketplace]/[...path]-scoped. Proposed: the skill page composed as the agent detail page is, with an identity header, Overview and Files tabs, and a main column beside a card column. */

import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { useRouter } from 'next/navigation';
import {
  Anchor,
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CopyButton,
  DataTable,
  Grid,
  Heading,
  Icon,
  Input,
  Popover,
  PopoverContent,
  PopoverTrigger,
  SegmentedControl,
  Separator,
  Show,
  Stack,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  Text,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@runkora/hades';
import type { DataTableColumn } from '@runkora/hades';
import { CODE_LINE_HEIGHT, InstructionsMarkdown, ManagedInGitBadge } from '@runkora/components';
import { relativeTime } from '@runkora/lib/relative-time';
import type { Marketplace, Skill, SkillSummary } from '@runkora/shared/api';
import { plural } from '@runkora/utils';
import { usePreferences } from '../../../../_preferences/preferences-context';
import { NewBundleWizard } from '../../../_components/new-bundle-wizard-proposed';
import { FavouriteButton } from '../../../_components/skill-chips';
import { bundleSkills } from '../../../_components/skill-bundles-proposed-fixtures';
import type { SkillBundle } from '../../../_components/skill-bundles-proposed-fixtures';
import { formatBytes } from '../../../_components/skill-format';
import { SKILL_MD, useSkillFiles } from '../../../_hooks/use-skill-files';
import { skillKey, toggleFavouriteKey } from '../../../_types';
import { OpenFile, bodyWithoutTitle } from './skill-detail';
import { SkillFilesCard } from './skill-files-card';
import { SHORT_COMMIT, folderUrl, refLabel, repoUrl } from './skill-header';

type MarkdownView = 'rendered' | 'raw';
type SkillTab = 'overview' | 'files';

/** The agent Instructions card's fade over a clamped body. */
const FADE = 'linear-gradient(to bottom, black calc(100% - 4rem), transparent)';

interface Props {
  skill: Skill;
  /** Undefined when the Marketplace list could not be read; the Synced row then goes. */
  marketplace?: Marketplace;
  bundles: SkillBundle[];
  candidates: SkillBundle[];
  /** The skills the New bundle wizard can add. */
  catalog: SkillSummary[];
  /** Opens the header's Add to bundle, with this search typed. */
  addToBundle?: { query?: string };
  initialTab?: SkillTab;
}

export function SkillDetailProposed({
  skill,
  marketplace,
  bundles: initialBundles,
  candidates: initialCandidates,
  catalog,
  addToBundle,
  initialTab = 'overview',
}: Props) {
  const { files, selected, content, failure, open } = useSkillFiles(skill);
  const { preferences, updatePreferences } = usePreferences();
  const key = skillKey(skill);
  const favourite = preferences.skills.favouriteSkills.includes(key);
  const [tab, setTab] = useState<SkillTab>(initialTab);
  const [bundles, setBundles] = useState(initialBundles);
  const [candidates, setCandidates] = useState(initialCandidates);
  const [creating, setCreating] = useState(false);
  const add = (b: SkillBundle) => {
    setBundles([...bundles, b]);
    setCandidates(candidates.filter((c) => c.slug !== b.slug));
  };
  const picker = { candidates, onAdd: add, onNew: () => setCreating(true) };
  const filesCard = <SkillFilesCard files={files} selectedPath={selected.path} onSelect={open} />;

  return (
    <Stack gap="comfortable">
      {creating && (
        <NewBundleWizard
          catalog={catalog}
          draft={{ skills: bundleSkills([skill.name]) }}
          onClose={() => setCreating(false)}
        />
      )}

      {/* The agent detail header: icon tile, title and badge, identifier line, then the actions. */}
      <Stack direction="horizontal" align="start" justify="between" wrap gap="comfortable">
        <Stack direction="horizontal" align="start" gap="cozy" minWidth="none">
          <Icon name="file" size="lg" color="accent" container containerVariant="accent" label="" />
          <Stack gap="tight" minWidth="none">
            <Stack direction="horizontal" align="center" gap="snug" wrap>
              <Heading variant="title">{skill.title}</Heading>
              <Badge variant="secondary" size="sm">
                {skill.origin === 'internal' ? 'Internal' : 'External'}
              </Badge>
            </Stack>
            <IdentifierLine skill={skill} />
            <Stack maxWidth="document" minWidth="none">
              {skill.description ? (
                <Tooltip>
                  <TooltipTrigger asChild>
                    <Text size="supporting" color="muted" truncate>
                      {skill.description}
                    </Text>
                  </TooltipTrigger>
                  <TooltipContent>{skill.description}</TooltipContent>
                </Tooltip>
              ) : (
                <Text size="supporting" color="subtle">
                  No description in SKILL.md.
                </Text>
              )}
            </Stack>
          </Stack>
        </Stack>
        <Stack direction="horizontal" align="center" gap="snug">
          <FavouriteButton
            favourite={favourite}
            onToggle={() => updatePreferences((prev) => toggleFavouriteKey(prev, key))}
          />
          <Button asChild variant="outline" size="sm">
            <a href={folderUrl(skill)} target="_blank" rel="noopener noreferrer">
              <Icon name="external-link" size="xs" />
              View source
            </a>
          </Button>
          <AddToBundle
            {...picker}
            variant="default"
            size="sm"
            initialOpen={!!addToBundle}
            initialQuery={addToBundle?.query}
          />
        </Stack>
      </Stack>

      <Tabs value={tab} onValueChange={(v) => setTab(v as SkillTab)}>
        <TabsList>
          <TabsTrigger value="overview" icon="activity">
            Overview
          </TabsTrigger>
          <TabsTrigger value="files" icon="folder">
            Files
          </TabsTrigger>
        </TabsList>

        <TabsContent value="overview">
          {/* The agent overview's columns: full width stacked, side by side from xl. */}
          <Stack direction={{ base: 'vertical', xl: 'horizontal' }} gap="comfortable">
            <Stack gap="comfortable" grow minWidth="none">
              <SkillMdCard content={skill.content} fill />
            </Stack>
            <Stack
              gap="comfortable"
              minWidth={{ base: 'none', xl: 'detail-panel' }}
              maxWidth={{ base: 'full', xl: 'detail-panel' }}
              shrink={false}
            >
              <BundlesCard
                bundles={bundles}
                addTo={<AddToBundle {...picker} variant="ghost" size="sm" label="Add" />}
              />
              <DetailsCard skill={skill} marketplace={marketplace} />
            </Stack>
          </Stack>
        </TabsContent>

        <TabsContent value="files">
          {/* The shipped skill page's file view; below xl the tree sits above the open file. */}
          <Stack gap="comfortable">
            <Show below="xl">{filesCard}</Show>
            <Stack direction="horizontal" align="start" gap="comfortable">
              <Stack grow minWidth="none">
                <OpenFile
                  path={selected.path}
                  size={selected.size}
                  content={content}
                  failure={failure}
                  onRetry={() => open(selected.path)}
                  onBack={() => open(SKILL_MD)}
                />
              </Stack>
              <Show above="xl">
                <Stack gap="comfortable" minWidth="detail-panel" maxWidth="detail-panel">
                  {filesCard}
                </Stack>
              </Show>
            </Stack>
          </Stack>
        </TabsContent>
      </Tabs>
    </Stack>
  );
}

/** A searchable list of the bundles the skill is not in, as the triggers CatalogPicker. A bundle declared in git
 * changes only in git, so it is listed but disabled. New bundle stays pinned below the list. */
function AddToBundle({
  candidates,
  initialOpen = false,
  initialQuery = '',
  onAdd,
  onNew,
  variant,
  size,
  label = 'Add to bundle',
}: {
  candidates: SkillBundle[];
  initialOpen?: boolean;
  initialQuery?: string;
  onAdd: (bundle: SkillBundle) => void;
  onNew: () => void;
  /** The trigger's look: the filled primary action in the header, ghost as the Bundles card's text action. */
  variant: 'default' | 'ghost';
  size: 'xs' | 'sm';
  label?: string;
}) {
  const [open, setOpen] = useState(initialOpen);
  const [query, setQuery] = useState(initialQuery);
  const q = query.trim().toLowerCase();
  const matches = candidates.filter((b) => b.name.toLowerCase().includes(q));
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button variant={variant} size={size}>
          <Icon name="plus" size="xs" />
          {label}
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end">
        <Stack gap="tight">
          <Input
            compact
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Search bundles"
            aria-label="Search bundles"
          />
          {/* Grid inside the scroller: flex children would shrink to fit maxHeight and overlap. */}
          <Stack maxHeight="scroll-md" overflowY="auto">
            {matches.length === 0 ? (
              <Stack paddingInline="snug" paddingBlock="snug">
                <Text size="supporting" color="subtle">
                  {candidates.length ? 'No bundles match.' : 'The skill is in every bundle.'}
                </Text>
              </Stack>
            ) : (
              <Grid cols={1} gap="none">
                {matches.map((b) => (
                  <Button
                    key={b.slug}
                    variant="ghost"
                    size="sm"
                    fullWidth
                    disabled={b.declared}
                    onClick={() => {
                      setOpen(false);
                      onAdd(b);
                    }}
                  >
                    <Stack direction="horizontal" align="center" gap="snug" grow minWidth="none">
                      <Stack grow align="start" minWidth="none">
                        <Text as="span" size="supporting" truncate>
                          {b.name}
                        </Text>
                      </Stack>
                      {b.declared && (
                        <Text as="span" size="micro" color="subtle">
                          Managed in git
                        </Text>
                      )}
                    </Stack>
                  </Button>
                ))}
              </Grid>
            )}
          </Stack>
          <Separator />
          <Button
            variant="ghost"
            size="sm"
            fullWidth
            onClick={() => {
              setOpen(false);
              onNew();
            }}
          >
            <Stack direction="horizontal" align="center" gap="snug" grow>
              <Icon name="plus" size="xs" color="muted" label="" />
              <Text as="span" size="supporting">
                New bundle…
              </Text>
            </Stack>
          </Button>
        </Stack>
      </PopoverContent>
    </Popover>
  );
}

const dot = (
  <Text as="span" size="supporting" color="subtle">
    ·
  </Text>
);

/** The agent header's mono identifier line: name, Marketplace repository, version. */
function IdentifierLine({ skill }: { skill: Skill }) {
  return (
    <Stack direction="horizontal" align="center" gap="snug" wrap>
      <Text as="span" mono size="supporting" color="subtle">
        {skill.name}
      </Text>
      {dot}
      <Stack direction="horizontal" align="center" gap="tight">
        <Icon name="github" size="xs" color="subtle" label="" />
        <Text as="span" mono size="supporting" color="subtle">
          {skill.repository}
        </Text>
      </Stack>
      {skill.version && (
        <>
          {dot}
          <Text as="span" mono size="supporting" color="subtle">
            v{skill.version}
          </Text>
        </>
      )}
    </Stack>
  );
}

/** SKILL.md as the agent Instructions card: Rendered and Raw, copy, and a clamp with Expand. */
function SkillMdCard({ content, fill }: { content: string; fill?: boolean }) {
  const [view, setView] = useState<MarkdownView>('rendered');
  const [expanded, setExpanded] = useState(false);
  const [overflows, setOverflows] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const lines = content.replace(/\n$/, '').split('\n').length;
  const bytes = new TextEncoder().encode(content).length;

  // The clamp only offers Expand when the text is taller than the clamp, at any width.
  useEffect(() => {
    const el = box.current;
    if (!el || expanded) return;
    const measure = () => setOverflows(el.scrollHeight > el.clientHeight + 1);
    measure();
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [content, view, expanded]);

  const clamped = overflows && !expanded;
  return (
    <Stack asChild grow={fill}>
      <Card column>
        <CardHeader
          compact
          title={SKILL_MD}
          description={`${formatBytes(bytes)} · ${lines} lines`}
          divider
          action={
            <Stack direction="horizontal" align="center" gap="snug">
              <SegmentedControl
                aria-label="SKILL.md view"
                value={view}
                onChange={(v) => setView(v as MarkdownView)}
                options={[
                  { value: 'rendered', label: 'Rendered' },
                  { value: 'raw', label: 'Raw' },
                ]}
              />
              <CopyButton value={content} label="Copy SKILL.md" />
            </Stack>
          }
        />
        <CardContent padded>
          <Stack gap="snug" align="start">
            <Stack
              ref={box}
              align="stretch"
              overflow="hidden"
              maxHeight={expanded ? undefined : 'scroll-lg'}
              style={clamped ? { maskImage: FADE, WebkitMaskImage: FADE } : undefined}
            >
              {view === 'rendered' ? (
                <InstructionsMarkdown content={bodyWithoutTitle(content)} />
              ) : (
                <Text
                  mono
                  size="caption"
                  color="muted"
                  preserveWhitespace
                  style={{ lineHeight: CODE_LINE_HEIGHT }}
                >
                  {content}
                </Text>
              )}
            </Stack>
            {(overflows || expanded) && (
              <Button
                variant="ghost"
                size="sm"
                aria-expanded={expanded}
                onClick={() => setExpanded((o) => !o)}
              >
                {expanded ? 'Collapse' : 'Expand'}
              </Button>
            )}
          </Stack>
        </CardContent>
      </Card>
    </Stack>
  );
}

/** The bundles holding the skill, as the agent Recent Runs list: a titled table without headers. */
function BundlesCard({ bundles, addTo }: { bundles: SkillBundle[]; addTo: React.ReactNode }) {
  const router = useRouter();
  const columns = useMemo<DataTableColumn<SkillBundle>[]>(
    () => [
      {
        id: 'bundle',
        header: 'Bundle',
        gridWidth: 'minmax(0, 1fr)',
        locked: true,
        // A run row's shape: title over a caption line, chips on the right.
        cell: (b) => (
          <Stack direction="horizontal" align="center" gap="cozy" grow minWidth="none">
            <Stack gap="tight" grow minWidth="none">
              <Text size="body" weight="emphasis" truncate title={b.name}>
                {b.name}
              </Text>
              <Text as="span" size="caption" color="muted" tabular truncate>
                {b.agents.length ? plural(b.agents.length, 'agent', 'agents') : 'No agents'}
              </Text>
            </Stack>
            {b.declared && <ManagedInGitBadge />}
            <Icon name="chevron-right" size="2xs" color="subtle" label="" />
          </Stack>
        ),
      },
    ],
    [],
  );

  return (
    <DataTable
      data={bundles}
      columns={columns}
      getRowKey={(b) => b.slug}
      noun="bundles"
      hideHeader
      columnToggle={false}
      emptyMessage="Not in a bundle."
      toolbarTitle={
        <Text size="supporting" weight="emphasis" tabular>
          Bundles ({bundles.length})
        </Text>
      }
      toolbarActions={addTo}
      onRowClick={(b) => router.push(`/skills/bundles/${b.slug}`)}
      rowLabel={(b) => `Open ${b.name}`}
    />
  );
}

const noSubscription = () => () => {};

/** The shipped Source card's rows, without the Marketplace and Origin the header already shows, plus the frontmatter's tags and tools. */
function DetailsCard({ skill, marketplace }: { skill: Skill; marketplace?: Marketplace }) {
  // Synced is relative to now; it renders after hydration to match the server's HTML.
  const hydrated = useSyncExternalStore(
    noSubscription,
    () => true,
    () => false,
  );
  const link = (href: string, text: string) => (
    <Anchor href={href} target="_blank" rel="noopener noreferrer">
      {text}
    </Anchor>
  );
  // Tags and Tools hold chips, which wrap inside the value cell instead of truncating.
  const rows: { label: string; value?: React.ReactNode; chips?: React.ReactNode[] }[] = [
    { label: 'Repository', value: link(repoUrl(skill), skill.repository) },
    { label: 'Ref', value: refLabel(skill.ref) },
    { label: 'Commit', value: skill.commit.slice(0, SHORT_COMMIT) },
    { label: 'Folder', value: link(folderUrl(skill), skill.path) },
    ...(skill.tags.length
      ? [
          {
            label: 'Tags',
            chips: skill.tags.map((tag) => (
              <Badge key={tag} variant="secondary" size="sm">
                {tag}
              </Badge>
            )),
          },
        ]
      : []),
    ...(skill.tools.length
      ? [
          {
            label: 'Tools',
            chips: skill.tools.map((tool) => (
              <Badge key={tool} variant="elevated" size="sm" mono>
                {tool}
              </Badge>
            )),
          },
        ]
      : []),
    ...(marketplace?.syncedAt
      ? [{ label: 'Synced', value: hydrated ? relativeTime(marketplace.syncedAt) : '' }]
      : []),
  ];

  return (
    <Card>
      <CardHeader compact title="Details" divider />
      <CardContent padded>
        <Stack gap="cozy">
          {rows.map((row) => (
            <Stack
              key={row.label}
              direction="horizontal"
              align="center"
              justify="between"
              gap="comfortable"
            >
              <Stack shrink noWrap>
                <Text as="span" size="caption" color="subtle">
                  {row.label}
                </Text>
              </Stack>
              {row.chips ? (
                <Stack direction="horizontal" justify="end" wrap gap="tight" minWidth="none">
                  {row.chips}
                </Stack>
              ) : (
                <Stack minWidth="none">
                  <Text
                    as="span"
                    mono
                    size="caption"
                    weight="emphasis"
                    color="muted"
                    truncate="start"
                    align="end"
                  >
                    {row.value}
                  </Text>
                </Stack>
              )}
            </Stack>
          ))}
        </Stack>
      </CardContent>
    </Card>
  );
}
