'use client';

/** @tier 3 — skills-scoped. Proposed: the Skills page with Catalog and Bundles tabs, and the New bundle modal. */

import { useState } from 'react';
import {
  Anchor,
  Badge,
  Button,
  Card,
  CardContent,
  EmptyState,
  FormField,
  Grid,
  Icon,
  Input,
  Modal,
  ModalFooter,
  ModalHeader,
  PageSectionHeader,
  Separator,
  Stack,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  Text,
  Textarea,
} from '@runkora/hades';
import type { SkillSummary } from '@runkora/shared/api';
import { plural } from '@runkora/utils';
import { SkillsProvider } from '../_context/skills-context';
import type { SkillsOverview } from '../_types';
import { BundleSkillRow } from './bundle-skill-row-proposed';
import { bundleSkills, keyOf } from './skill-bundles-proposed-fixtures';
import type { BundleSkill, SkillBundle } from './skill-bundles-proposed-fixtures';
import { SkillPicker } from './skill-picker-proposed';
import { Browse, Summary } from './skills-page';

const toSlug = (name: string) =>
  name
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9]+/g, '-');

function BundleRow({ bundle }: { bundle: SkillBundle }) {
  const names = bundle.skills.map((s) => s.skill.title);
  const skills = plural(bundle.skills.length, 'skill', 'skills');
  const agents = plural(bundle.agents.length, 'agent', 'agents');
  return (
    <Stack direction="horizontal" align="center" gap="cozy" padding="comfortable">
      <Icon name="library" size="sm" color="accent" container containerVariant="accent" label="" />
      <Stack grow gap="tight" minWidth="none">
        <Stack direction="horizontal" align="center" gap="snug">
          <Text as="span" size="supporting" weight="heavy">
            <Anchor href={`/skills/bundles/${bundle.slug}`}>{bundle.name}</Anchor>
          </Text>
          {bundle.declared && (
            <Badge variant="dim" size="sm">
              <Icon name="git-branch" size="2xs" label="" />
              git
            </Badge>
          )}
        </Stack>
        <Text as="span" size="caption" color="muted" truncate>
          {bundle.description}
        </Text>
        <Stack direction="horizontal" align="center" gap="cozy" wrap>
          {names.map((n) => (
            <Stack key={n} direction="horizontal" align="center" gap="tight">
              <Icon name="scroll-text" size="2xs" color="subtle" label="" />
              <Text as="span" size="micro" color="subtle">
                {n}
              </Text>
            </Stack>
          ))}
        </Stack>
      </Stack>
      <Stack gap="tight" align="end" shrink={false}>
        <Text as="span" size="caption" tabular>
          {skills}
        </Text>
        <Text as="span" size="caption" color="subtle" tabular>
          {bundle.agents.length ? agents : 'No agents'}
        </Text>
      </Stack>
    </Stack>
  );
}

function BundleList({ bundles, onNew }: { bundles: SkillBundle[]; onNew: () => void }) {
  if (!bundles.length)
    return (
      <EmptyState
        icon="library"
        title="No bundles yet"
        description="A bundle groups skills from any Marketplace. Assign it to an agent and its runs start with every skill in it."
        action={
          <Button size="sm" onClick={onNew}>
            <Icon name="plus" size="xs" />
            New bundle
          </Button>
        }
      />
    );
  return (
    <Card>
      <CardContent flush>
        {bundles.map((b, i) => (
          <Stack key={b.slug} gap="none">
            {i > 0 && <Separator />}
            <BundleRow bundle={b} />
          </Stack>
        ))}
      </CardContent>
    </Card>
  );
}

export function NewBundleModal({
  catalog,
  initial = [],
  initialQuery,
  catalogFailed = false,
}: {
  catalog: SkillSummary[];
  initial?: BundleSkill[];
  initialQuery?: string;
  /** The catalog failed to load; a retry in the mockup loads it. */
  catalogFailed?: boolean;
}) {
  const [skills, setSkills] = useState(initial);
  const [failed, setFailed] = useState(catalogFailed);
  const [name, setName] = useState(initial.length ? 'Report writing' : '');
  // The slug follows the name until the user types their own.
  const [ownSlug, setOwnSlug] = useState<string | null>(null);
  const slug = ownSlug ?? toSlug(name);
  return (
    <Modal open onClose={() => undefined} size="lg">
      <ModalHeader title="New bundle" description="Group skills from any Marketplace." />
      <Stack gap="relaxed" paddingInline="comfortable" paddingBlock="cozy">
        <Grid cols={2} gap="comfortable">
          <FormField label="Name" required>
            <Input value={name} onChange={(e) => setName(e.target.value)} maxLength={64} />
          </FormField>
          <FormField label="Slug" hint="Used in the bundle's address and in git declarations.">
            <Input
              mono
              value={slug}
              onChange={(e) => setOwnSlug(toSlug(e.target.value))}
              maxLength={64}
              aria-label="Slug"
            />
          </FormField>
        </Grid>
        <FormField label="Description" hint="Optional.">
          <Textarea rows={2} />
        </FormField>
        <Stack gap="cozy">
          <Stack direction="horizontal" align="baseline" gap="snug">
            <Text as="span" size="caption" weight="heavy" color="muted">
              Skills
            </Text>
            <Text as="span" size="caption" color="subtle" tabular>
              {skills.length}
            </Text>
          </Stack>
          {skills.length > 0 && (
            <Card>
              <CardContent flush>
                {skills.map((s, i) => (
                  <Stack key={keyOf(s)} gap="none">
                    {i > 0 && <Separator />}
                    <BundleSkillRow
                      item={s}
                      onRemove={() => setSkills(skills.filter((x) => keyOf(x) !== keyOf(s)))}
                    />
                  </Stack>
                ))}
              </CardContent>
            </Card>
          )}
          <SkillPicker
            catalog={catalog}
            taken={skills.map(keyOf)}
            initialQuery={initialQuery}
            onRetry={failed ? () => setFailed(false) : undefined}
            onAdd={(s) => setSkills([...skills, ...bundleSkills([s.name])])}
          />
        </Stack>
      </Stack>
      <Separator />
      <ModalFooter justify="end">
        <Button variant="outline" size="sm">
          Cancel
        </Button>
        <Button size="sm" disabled={!name || skills.length === 0}>
          Create bundle
        </Button>
      </ModalFooter>
    </Modal>
  );
}

interface Props {
  initialOverview: SkillsOverview;
  bundles: SkillBundle[];
  catalog: SkillSummary[];
  initialTab?: 'catalog' | 'bundles';
  newBundle?: { initial?: BundleSkill[]; initialQuery?: string; catalogFailed?: boolean };
}

export function SkillsPageProposed({
  initialOverview,
  bundles,
  catalog,
  initialTab = 'bundles',
  newBundle,
}: Props) {
  const [tab, setTab] = useState(initialTab);
  const [creating, setCreating] = useState(!!newBundle);
  return (
    <SkillsProvider initialData={initialOverview} initialError={null}>
      <Stack gap="comfortable">
        <Stack gap="none">
          <PageSectionHeader
            title="Skills"
            description="Find a skill for a job, and group skills into bundles for your agents."
            action={
              tab === 'bundles' && bundles.length > 0 ? (
                <Button size="sm" onClick={() => setCreating(true)}>
                  <Icon name="plus" size="xs" />
                  New bundle
                </Button>
              ) : undefined
            }
          />
          <Summary allSkills={catalog.length} />
        </Stack>
        <Tabs value={tab} onValueChange={(v) => setTab(v as typeof tab)}>
          <TabsList>
            <TabsTrigger value="catalog" icon="scroll-text">
              Catalog
            </TabsTrigger>
            <TabsTrigger value="bundles" icon="library">
              Bundles
            </TabsTrigger>
          </TabsList>
          <TabsContent value="catalog">
            <Browse allSkills={catalog.length} />
          </TabsContent>
          <TabsContent value="bundles">
            <BundleList bundles={bundles} onNew={() => setCreating(true)} />
          </TabsContent>
        </Tabs>
      </Stack>
      {creating && (
        <NewBundleModal
          catalog={catalog}
          initial={newBundle?.initial}
          initialQuery={newBundle?.initialQuery}
          catalogFailed={newBundle?.catalogFailed}
        />
      )}
    </SkillsProvider>
  );
}
