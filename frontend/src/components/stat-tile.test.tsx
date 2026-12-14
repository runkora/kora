import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { Text } from '@runkora/hades';
import { StatTile } from './stat-tile';

const props = {
  label: 'Tokens',
  value: '12,000',
  period: 'Last 7 days',
  trailing: '25% cached',
  segments: [
    { label: 'cached', value: 3000, text: '3,000' },
    { label: 'uncached', value: 9000 },
  ],
};

describe('StatTile', () => {
  it('renders the formatted metric and uses the supplied segment text when available', () => {
    render(<StatTile {...props} />);
    for (const text of [
      'Tokens',
      '12,000',
      'Last 7 days',
      '25% cached',
      '3,000 cached',
      '9000 uncached',
    ]) {
      expect(screen.getByText(text)).toBeVisible();
    }
  });

  it.each([
    ['Tokens', 'clock', 'clock'],
    ['Tokens', undefined, 'zap'],
    ['Input tokens', undefined, 'activity'],
  ] as const)('renders the %s icon with override %s as %s', (label, icon, expected) => {
    const { container } = render(<StatTile {...props} label={label} icon={icon} />);
    expect(container.querySelector('[data-slot="icon"]')).toHaveClass('lucide-' + expected);
  });

  it('shows a custom body in place of the legend', () => {
    render(
      <StatTile {...props} label="Input tokens">
        <Text>Per model</Text>
      </StatTile>,
    );
    expect(screen.getByText('Input tokens')).toBeVisible();
    expect(screen.getByText('Per model')).toBeVisible();
    expect(screen.queryByText('3,000 cached')).toBeNull();
  });
});
