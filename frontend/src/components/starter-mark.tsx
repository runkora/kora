'use client';

/**
 * @tier 2 — kora-domain-aware: run starters and trigger kinds. Who started a run as one round
 * mark. Used by: the agents pages' run rows, the Runs page.
 */

import {
  Avatar,
  Icon,
  Stack,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  type IconName,
} from '@runkora/hades';
import type { RunSource, TriggerKind } from '@runkora/shared/api';
import { useState } from 'react';
import { PROVIDER_NAME } from './run-source-chips';

const TRIGGER_KIND_ICON: Record<TriggerKind, IconName> = {
  webhook: 'zap',
  scheduled: 'clock',
  manual: 'play',
  event: 'activity',
};

/** The icon for a trigger of the given kind; `zap` for a run recorded without one. */
export function triggerKindIcon(kind: TriggerKind | null): IconName {
  return (kind && TRIGGER_KIND_ICON[kind]) ?? 'zap';
}

/** The parts of a run row that say who started it. */
export interface StarterMarkRun {
  createdBy: string;
  createdByName: string | null;
  startedByTrigger: {
    triggerId: string;
    triggerName: string | null;
    triggerKind: TriggerKind | null;
    /** Who caused the trigger's delivery, when the run records it. */
    sender?: {
      /** Null for an outside account that reports no name. */
      name: string | null;
      matched: boolean;
      provider?: RunSource['provider'] | null;
    } | null;
  } | null;
}

export interface StarterMarkProps {
  row: StarterMarkRun;
}

/**
 * Cuts the 24px avatar, with a 1px gap, out of the trigger mark it overlaps. The avatar is
 * translucent, so without the cut the trigger mark shows through it. The cut sits at 12px in a
 * 100px mask, and the mask moves with the slide so the cut stays under the avatar.
 */
const NOTCH =
  'radial-gradient(circle at 12px 50%, transparent 12.5px, var(--color-foreground) 13px)';
const SLIDE = '150ms ease-out';

/** The trigger mark's style for a margin from the avatar: overlapped when negative. */
function notched(margin: number): React.CSSProperties {
  // The avatar's centre is 12px plus the margin left of the trigger mark.
  const position = `${-24 - margin}px 0`;
  return {
    marginLeft: margin,
    maskImage: NOTCH,
    WebkitMaskImage: NOTCH,
    maskSize: '100px 100%',
    WebkitMaskSize: '100px 100%',
    maskRepeat: 'no-repeat',
    WebkitMaskRepeat: 'no-repeat',
    maskPosition: position,
    WebkitMaskPosition: position,
    transition: `margin-left ${SLIDE}, mask-position ${SLIDE}, -webkit-mask-position ${SLIDE}`,
  };
}

/** A trigger kind's icon as a round mark. */
function TriggerMark({ kind }: { kind: TriggerKind | null }) {
  return (
    <Icon name={triggerKindIcon(kind)} size="2xs" container circle containerVariant="accent" />
  );
}

/**
 * Who started the run: a person's initials or the trigger kind's icon. A trigger's sender matched
 * to a person shows as that person over the trigger's mark, and the two slide apart on hover or
 * focus; an unmatched sender is named in the tooltip.
 */
export function StarterMark({ row }: StarterMarkProps) {
  const [apart, setApart] = useState(false);
  const trigger = row.startedByTrigger;
  const sender = trigger?.sender;
  const triggerName = trigger ? (trigger.triggerName ?? trigger.triggerId) : null;
  const person = sender?.matched ? sender.name : null;
  const name = person ?? triggerName ?? row.createdByName ?? row.createdBy;
  const outside =
    sender?.name ??
    (sender?.provider
      ? `an unrecognized ${PROVIDER_NAME[sender.provider]} user`
      : 'an unrecognized sender');
  const tooltip = !sender
    ? `Started by ${name}`
    : `Started by ${person ?? outside} via ${triggerName}`;
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        {/* Focusable, so a keyboard user can open the tooltip the mark stands for. */}
        <Stack
          direction="horizontal"
          align="center"
          gap="none"
          shrink
          role="img"
          aria-label={tooltip}
          tabIndex={0}
          onMouseEnter={() => setApart(true)}
          onMouseLeave={() => setApart(false)}
          onFocus={() => setApart(true)}
          onBlur={() => setApart(false)}
        >
          {trigger && person ? (
            <>
              <Stack style={{ position: 'relative', zIndex: 1 }}>
                <Avatar name={person} size="2xs" />
              </Stack>
              <Stack style={notched(apart ? 2 : -6)}>
                <TriggerMark kind={trigger.triggerKind} />
              </Stack>
            </>
          ) : trigger ? (
            <TriggerMark kind={trigger.triggerKind} />
          ) : (
            <Avatar name={name} size="2xs" />
          )}
        </Stack>
      </TooltipTrigger>
      <TooltipContent>{tooltip}</TooltipContent>
    </Tooltip>
  );
}
