'use client';

import { Select, Stack, Text } from '@runkora/hades';

// ── Types ─────────────────────────────────────────────────────────────────────

export type Granularity = 'daily' | 'weekly' | 'monthly';
export type Period = '7d' | '14d' | '30d' | '90d' | '180d' | '365d';

interface TableControlsProps {
  granularity: Granularity;
  period: Period;
  onGranularityChange: (g: Granularity) => void;
  onPeriodChange: (p: Period) => void;
}

// ── Inline select ─────────────────────────────────────────────────────────────

interface UsageChoiceProps<T extends string> {
  label: string;
  value: T;
  options: { value: T; label: string }[];
  onChange: (v: T) => void;
}

function UsageChoice<T extends string>({ label, value, options, onChange }: UsageChoiceProps<T>) {
  return (
    <Stack direction="horizontal" align="center" gap="tight">
      <Text size="caption" color="subtle">
        {label}
      </Text>
      <Select
        variant="borderless"
        compact
        aria-label={label}
        value={value}
        options={options}
        onValueChange={(next) => onChange(next as T)}
      />
    </Stack>
  );
}

// ── TableControls ─────────────────────────────────────────────────────────────

const GRANULARITY_OPTIONS: { value: Granularity; label: string }[] = [
  { value: 'daily', label: 'Daily' },
  { value: 'weekly', label: 'Weekly' },
  { value: 'monthly', label: 'Monthly' },
];

const PERIOD_OPTIONS: { value: Period; label: string }[] = [
  { value: '7d', label: 'Last 7 days' },
  { value: '14d', label: 'Last 14 days' },
  { value: '30d', label: 'Last 30 days' },
  { value: '90d', label: 'Last 90 days' },
  { value: '180d', label: 'Last 180 days' },
  { value: '365d', label: 'Last year' },
];

export function TableControls({
  granularity,
  period,
  onGranularityChange,
  onPeriodChange,
}: TableControlsProps) {
  return (
    <Stack direction="horizontal" wrap align="center" gap="snug">
      <UsageChoice
        label="Granularity"
        value={granularity}
        options={GRANULARITY_OPTIONS}
        onChange={onGranularityChange}
      />
      <UsageChoice
        label="Period"
        value={period}
        options={PERIOD_OPTIONS}
        onChange={onPeriodChange}
      />
    </Stack>
  );
}
