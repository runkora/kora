/** @tier 3 — Formatting shared by the skill and bundle reports. */
import { fmtNum, plural } from '@runkora/utils';

const percent = new Intl.NumberFormat('en-US', { style: 'percent', maximumFractionDigits: 1 })
  .format;

export function usageRate(used: number, attached: number) {
  return attached ? used / attached : 0;
}

export function formatRate(used: number, attached: number) {
  return attached ? percent(usageRate(used, attached)) : '—';
}

// Retain thousands separators on high-volume reports.
export function usageCount(n: number, noun: 'run' | 'invocation') {
  return n < 1000 ? plural(n, noun, noun + 's') : fmtNum(n) + ' ' + noun + 's';
}
