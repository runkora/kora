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

/** Separates overlapped marks, as the run page's People stack does. */
const RING = '0 0 0 2px var(--color-background)';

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

/** A trigger kind's icon as a round mark. */
function TriggerMark({ kind }: { kind: TriggerKind | null }) {
  return (
    <Icon name={triggerKindIcon(kind)} size="2xs" container circle containerVariant="accent" />
  );
}

/**
 * Who started the run: a person's initials or the trigger kind's icon. A trigger's sender matched
 * to a person shows as that person over the trigger's mark, and the two part while the tooltip is
 * open; an unmatched sender is named in the tooltip.
 */
export function StarterMark({ row }: StarterMarkProps) {
  const [open, setOpen] = useState(false);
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
    <Tooltip onOpenChange={setOpen}>
      <TooltipTrigger asChild>
        {/* Focusable, so a keyboard user can open the tooltip the mark stands for. */}
        <Stack
          direction="horizontal"
          align="center"
          shrink
          role="img"
          aria-label={tooltip}
          tabIndex={0}
        >
          {trigger && person ? (
            <>
              <Stack
                style={{ position: 'relative', zIndex: 1, borderRadius: 999, boxShadow: RING }}
              >
                <Avatar name={person} size="2xs" />
              </Stack>
              <Stack style={{ marginLeft: open ? 2 : -6, borderRadius: 999, boxShadow: RING }}>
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
