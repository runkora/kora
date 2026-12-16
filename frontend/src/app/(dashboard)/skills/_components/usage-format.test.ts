import { expect, it } from 'vitest';
import { formatRate, usageCount, usageRate } from './usage-format';

it('sorts an empty denominator as zero and displays an unavailable rate', () => {
  expect(usageRate(0, 0)).toBe(0);
  expect(formatRate(0, 0)).toBe('—');
  expect(formatRate(0, 1)).toBe('0%');
  expect(formatRate(2, 3)).toBe('66.7%');
});

it('keeps singular counts and groups large totals', () => {
  expect(usageCount(1, 'invocation')).toBe('1 invocation');
  expect(usageCount(10000, 'run')).toBe('10,000 runs');
});
