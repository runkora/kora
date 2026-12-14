'use client';

/** @tier 2 — Agent, run and skill metrics on the dashboard. Used by: agents, skills. */
import {
  Card,
  CardContent,
  CardFooter,
  Eyebrow,
  Heading,
  Icon,
  Stack,
  Text,
  donutSegmentColor,
} from '@runkora/hades';
import type { IconName } from '@runkora/hades';

const metricIcons = new Map<string, IconName>([
  ['Agents', 'bot'],
  ['Active runs', 'activity'],
  ['Total runs', 'play'],
  ['Completed runs', 'circle-check'],
  ['Median duration', 'clock'],
  ['Tokens', 'zap'],
  ['Spend', 'dollar-sign'],
  ['Bundle usage rate', 'activity'],
  ['Skill invocations', 'zap'],
]);

interface TileSegment {
  label: string;
  value: number;
  /** What the legend shows instead of the raw value, for example a formatted token count. */
  text?: string;
}

/** A proportional bar for the parts of one figure, in the same hue ramp as the spend ring. */
function SegmentBar({ segments }: { segments: TileSegment[] }) {
  return (
    <Stack direction="horizontal" gap="tight" style={{ height: '0.375rem' }}>
      {segments.map((seg, i) =>
        seg.value > 0 ? (
          <Stack
            key={seg.label}
            style={{
              flex: `${seg.value} 1 0`,
              borderRadius: '9999px',
              background: donutSegmentColor(i),
            }}
          />
        ) : null,
      )}
    </Stack>
  );
}

function SegmentLegend({ segments }: { segments: TileSegment[] }) {
  return (
    <Stack direction="horizontal" gap="snug" wrap>
      {segments.map((seg, i) => (
        <Stack key={seg.label} direction="horizontal" align="center" gap="snug">
          <Stack
            shrink
            style={{
              width: '0.5rem',
              height: '0.5rem',
              borderRadius: '9999px',
              background: donutSegmentColor(i),
            }}
          />
          <Text size="caption" color="muted">
            {seg.text ?? seg.value} {seg.label}
          </Text>
        </Stack>
      ))}
    </Stack>
  );
}

interface StatTileProps {
  label: string;
  icon?: IconName;
  value: string;
  segments?: TileSegment[];
  /** A custom body shown instead of the bar and legend, for a figure that is not a composition. */
  children?: React.ReactNode;
  /** The period or scope the figure covers, bottom left. */
  period: string;
  /** One extra fact, bottom right. */
  trailing: string;
}

/** Every tile has the same four parts in the same places: figure, bar, legend, footer. */
export function StatTile({
  label,
  icon,
  value,
  segments = [],
  children,
  period,
  trailing,
}: StatTileProps) {
  return (
    <Card column>
      <CardContent padded grow>
        <Stack gap="cozy" align="stretch">
          <Stack direction="horizontal" align="center" justify="between">
            <Eyebrow>{label}</Eyebrow>
            <Icon name={icon ?? metricIcons.get(label) ?? 'activity'} size="xs" />
          </Stack>
          <Heading variant="metric">{value}</Heading>
          {children ?? (
            <>
              <Stack justify="center" style={{ height: '1rem' }}>
                <SegmentBar segments={segments} />
              </Stack>
              <SegmentLegend segments={segments} />
            </>
          )}
        </Stack>
      </CardContent>
      <CardFooter compact justify="between">
        <Text size="caption" color="subtle">
          {period}
        </Text>
        <Text size="caption" color="muted">
          {trailing}
        </Text>
      </CardFooter>
    </Card>
  );
}
