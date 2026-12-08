'use client';

/** @tier 3 — skills-scoped. Proposed: search the catalog and add skills to a bundle. */

import { useState } from 'react';
import { Button, Card, CardContent, Icon, Input, Separator, Stack, Text } from '@runkora/hades';
import type { SkillSummary } from '@runkora/shared/api';
import { keyOf } from './skill-bundles-proposed-fixtures';

const SHOWN = 5;

function Row({ skill, onAdd }: { skill: SkillSummary; onAdd: () => void }) {
  return (
    <Stack direction="horizontal" align="center" gap="cozy" padding="cozy">
      <Icon
        name="scroll-text"
        size="sm"
        color="muted"
        container
        containerVariant="surface-subtle"
        label=""
      />
      <Stack grow gap="tight" minWidth="none">
        <Stack direction="horizontal" align="baseline" gap="snug" minWidth="none">
          <Text as="span" size="supporting" weight="heavy" truncate>
            {skill.title}
          </Text>
          <Text as="span" size="micro" mono color="subtle" truncate>
            {skill.marketplace}
          </Text>
        </Stack>
        <Text as="span" size="micro" color="muted" truncate>
          {skill.description}
        </Text>
      </Stack>
      <Button variant="outline" size="xs" onClick={onAdd} aria-label={`Add ${skill.title}`}>
        <Icon name="plus" size="xs" />
        Add
      </Button>
    </Stack>
  );
}

interface SkillPickerProps {
  catalog: SkillSummary[];
  /** Skills already in the bundle, left out of the results. */
  taken: string[];
  onAdd: (skill: SkillSummary) => void;
  initialQuery?: string;
  /** Set when the catalog could not be loaded; the picker then offers a retry. */
  onRetry?: () => void;
}

function LoadFailed({ onRetry }: { onRetry: () => void }) {
  return (
    <Stack padding="comfortable" align="center" gap="cozy" textAlign="center">
      <Icon name="triangle-alert" size="md" color="status-error" label="" />
      <Stack gap="tight" align="center">
        <Text size="supporting" weight="heavy">
          The skill catalog could not be loaded.
        </Text>
        <Text size="caption" color="subtle">
          Skills already in the bundle stay. Try again to search for more.
        </Text>
      </Stack>
      <Button variant="outline" size="xs" onClick={onRetry}>
        <Icon name="refresh-cw" size="xs" />
        Try again
      </Button>
    </Stack>
  );
}

export function SkillPicker({
  catalog,
  taken,
  onAdd,
  initialQuery = '',
  onRetry,
}: SkillPickerProps) {
  const [query, setQuery] = useState(initialQuery);
  const q = query.trim().toLowerCase();
  const marketplaces = new Set(catalog.map((s) => s.marketplace)).size;
  const results = catalog
    .filter((s) => !taken.includes(keyOf(s)))
    .filter(
      (s) =>
        !q ||
        s.title.toLowerCase().includes(q) ||
        s.name.includes(q) ||
        s.description.toLowerCase().includes(q),
    );

  return (
    <Stack gap="cozy">
      <Input
        compact
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        placeholder={
          onRetry
            ? 'Search skills'
            : `Search ${catalog.length} skills across ${marketplaces} Marketplaces`
        }
        aria-label="Search skills"
        disabled={!!onRetry}
      />
      <Card>
        <CardContent flush>
          {onRetry ? (
            <LoadFailed onRetry={onRetry} />
          ) : results.length === 0 ? (
            <Stack padding="comfortable" align="center">
              <Text size="caption" color="subtle">
                {q ? `No skills match "${query}".` : 'Every skill is in the bundle.'}
              </Text>
            </Stack>
          ) : (
            results.slice(0, SHOWN).map((s, i) => (
              <Stack key={keyOf(s)} gap="none">
                {i > 0 && <Separator />}
                <Row skill={s} onAdd={() => onAdd(s)} />
              </Stack>
            ))
          )}
          {!onRetry && results.length > SHOWN && (
            <>
              <Separator />
              <Stack padding="snug" align="center">
                <Text size="micro" color="subtle">
                  {results.length - SHOWN} more. Narrow the search to see them.
                </Text>
              </Stack>
            </>
          )}
        </CardContent>
      </Card>
    </Stack>
  );
}
