'use client';

/**
 * @tier 2 — kora-domain-aware: run source kinds, providers and origins. Links to what started a
 * run, as compact chips. Used by: the agent detail page's run rows, the run view's top bar, the
 * Runs page.
 */

import {
  Badge,
  Icon,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Stack,
  Text,
  type IconName,
} from '@runkora/hades';
import type { RunSource } from '@runkora/shared/api';
import { isSafeUrl } from '@runkora/lib/safe-url';

/** The icon of the system a run source points into. */
export const PROVIDER_ICON: Record<NonNullable<RunSource['provider']>, IconName> = {
  github: 'github',
  slack: 'slack',
  alertmanager: 'prometheus',
  plane: 'plane',
  gitlab: 'gitlab',
  atlassian: 'jira',
};

/** The name of the system a run source points into. */
export const PROVIDER_NAME: Record<NonNullable<RunSource['provider']>, string> = {
  github: 'GitHub',
  slack: 'Slack',
  alertmanager: 'Alertmanager',
  plane: 'Plane',
  gitlab: 'GitLab',
  atlassian: 'Jira',
};

/** A source's icon: a folder for a repository, a branch, or its provider's mark. */
export function sourceIcon(source: RunSource): IconName {
  if (source.kind === 'repository') return 'folder';
  if (source.kind === 'branch') return 'git-branch';
  return (source.provider && PROVIDER_ICON[source.provider]) ?? 'zap';
}

/**
 * How kora obtained a source, for its tooltip, the "+N" list and the run rail. Undefined for a
 * source the run's own delivery named. An inherited source names the run it was copied from, by a
 * short id unless fullId is set. Its text starts with "Linked", the word an inherited chip shows.
 */
export function sourceOrigin(source: RunSource, fullId = false): string | undefined {
  switch (source.origin) {
    case 'observed':
      return "Recorded from this run's activity";
    case 'inferred':
      return 'Inferred from a key in a branch or title';
    case 'inherited':
      if (!source.from_run) return 'Linked from another run';
      return `Linked from run ${fullId ? source.from_run : source.from_run.slice(0, 8)}`;
    default:
      return undefined;
  }
}

/** A source's label and then its origin, for a tooltip or an accessible name that holds the chip's visible text. */
const labelWithOrigin = (s: RunSource, origin: string | undefined) =>
  origin ? `${s.label} ${origin}` : s.label;

/** A source's key: its object key when it has one, else its URL. kora-agents keeps one source per key. */
export const sourceKey = (s: RunSource) => (s.object ? `object:${s.object.key}` : `url:${s.url}`);

// A chip sits inside a clickable row; its clicks must not also open the run.
const stop = (e: React.SyntheticEvent) => e.stopPropagation();

function SourceChip({ source }: { source: RunSource }) {
  const name = labelWithOrigin(source, sourceOrigin(source));
  return (
    <Badge asChild interactive variant="secondary" size="sm" shape="pill">
      <a
        href={source.url}
        target="_blank"
        rel="noopener noreferrer"
        aria-label={`${name} (opens in a new tab)`}
        title={name}
        style={{ maxWidth: '10rem', textDecoration: 'none' }}
      >
        <Icon name={sourceIcon(source)} size="xs" color="muted" shrink />
        <Text as="span" size="caption" color="foreground" truncate>
          {source.label}
        </Text>
        {source.origin === 'inherited' && (
          <Text as="span" size="caption" color="subtle">
            linked
          </Text>
        )}
      </a>
    </Badge>
  );
}

function MoreChip({ sources }: { sources: RunSource[] }) {
  return (
    <Popover>
      <Badge asChild interactive variant="dim" size="sm" shape="pill">
        <PopoverTrigger
          aria-label={`${sources.length} more ${sources.length === 1 ? 'link' : 'links'}`}
        >
          +{sources.length}
        </PopoverTrigger>
      </Badge>
      <PopoverContent align="end">
        <Stack gap="none" maxWidth="compact">
          {sources.map((source) => (
            <MoreLink key={sourceKey(source)} source={source} />
          ))}
        </Stack>
      </PopoverContent>
    </Popover>
  );
}

/** One link in the "+N" list, with its origin under its label. */
function MoreLink({ source }: { source: RunSource }) {
  const origin = sourceOrigin(source);
  return (
    <a
      href={source.url}
      target="_blank"
      rel="noopener noreferrer"
      aria-label={`${labelWithOrigin(source, origin)} (opens in a new tab)`}
      className="min-w-0 rounded-sm no-underline hover:bg-surface-overlay focus-visible:outline-2 focus-visible:outline-accent"
    >
      <Stack
        direction="horizontal"
        align="center"
        gap="snug"
        minWidth="none"
        paddingBlock="tight"
        paddingInline="snug"
      >
        <Icon name={sourceIcon(source)} size="xs" color="muted" shrink />
        <Stack gap="none" minWidth="none">
          <Text as="span" size="supporting" truncate title={source.label}>
            {source.label}
          </Text>
          {origin && (
            <Text as="span" size="caption" color="subtle" truncate>
              {origin}
            </Text>
          )}
        </Stack>
        <Icon name="external-link" size="xs" color="subtle" shrink />
      </Stack>
    </a>
  );
}

export interface RunSourceChipsProps {
  sources?: RunSource[] | null;
  /** How many delivery chips show before the rest fold into "+N". */
  max?: number;
}

/**
 * One chip per delivery (kind `trigger`), up to `max`; repository, branch and further links
 * fold into a "+N" chip that lists them. A run with no delivery link shows its first own link.
 */
export function RunSourceChips({ sources, max = 2 }: RunSourceChipsProps) {
  // Only http(s) URLs are linkable; anything else (e.g. javascript:) is dropped.
  const safe = (sources ?? []).filter((s) => isSafeUrl(s.url));
  if (safe.length === 0) return null;
  const deliveries = safe.filter((s) => s.kind === 'trigger');
  // With no delivery link, the run's own links come before what other runs in its chain hold.
  const own = safe.filter((s) => s.origin !== 'inherited');
  const shown = (deliveries.length > 0 ? deliveries : own.length > 0 ? own : safe).slice(0, max);
  const folded = safe.filter((s) => !shown.includes(s));
  return (
    <Stack
      direction="horizontal"
      align="center"
      justify="end"
      gap="tight"
      minWidth="none"
      onClick={stop}
      onKeyDown={stop}
    >
      {shown.map((source) => (
        <SourceChip key={sourceKey(source)} source={source} />
      ))}
      {folded.length > 0 && <MoreChip sources={folded} />}
    </Stack>
  );
}
