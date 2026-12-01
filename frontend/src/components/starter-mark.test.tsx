import { describe, expect, it } from 'vitest';
import { screen } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { StarterMark, triggerKindIcon, type StarterMarkRun } from './starter-mark';

describe('triggerKindIcon', () => {
  it.each([
    ['webhook', 'zap'],
    ['scheduled', 'clock'],
    ['manual', 'play'],
    ['event', 'activity'],
  ] as const)('marks a %s trigger with %s', (kind, icon) => {
    expect(triggerKindIcon(kind)).toBe(icon);
  });

  it('falls back to zap for a run recorded without a kind', () => {
    expect(triggerKindIcon(null)).toBe('zap');
  });
});

describe('StarterMark', () => {
  const row: StarterMarkRun = {
    createdBy: 'usr_dana',
    createdByName: 'Dana Lee',
    startedByTrigger: null,
  };

  it('names the trigger that started the run, whatever its kind', () => {
    renderWithProviders(
      <StarterMark
        row={{
          ...row,
          startedByTrigger: {
            triggerId: 'trg_nightly',
            triggerName: 'nightly dependency scan',
            triggerKind: 'scheduled',
          },
        }}
      />,
    );
    expect(screen.getByLabelText('Started by nightly dependency scan')).toBeInTheDocument();
  });

  const triggered = (
    sender: NonNullable<NonNullable<StarterMarkRun['startedByTrigger']>['sender']>,
  ): StarterMarkRun => ({
    createdBy: 'system',
    createdByName: null,
    startedByTrigger: {
      triggerId: 'trg_pr',
      triggerName: 'pr-review',
      triggerKind: 'webhook',
      sender,
    },
  });

  it("shows a trigger's matched sender as the person over the trigger's mark", () => {
    renderWithProviders(<StarterMark row={triggered({ name: 'Dana Lee', matched: true })} />);
    const mark = screen.getByRole('img', { name: 'Started by Dana Lee through pr-review' });
    expect(mark).toHaveTextContent('DL');
    // The trigger kind's icon sits behind the person.
    expect(mark.querySelector('svg')).not.toBeNull();
  });

  it('keeps the trigger mark for an unmatched sender and names the sender beside the trigger', () => {
    renderWithProviders(<StarterMark row={triggered({ name: 'dana-example', matched: false })} />);
    const mark = screen.getByRole('img', { name: 'Started by dana-example through pr-review' });
    // The trigger kind's icon, with no initials.
    expect(mark.querySelector('svg')).not.toBeNull();
    expect(mark).toHaveTextContent(/^$/);
  });

  it('names an unmatched sender with no name by its provider', () => {
    renderWithProviders(
      <StarterMark row={triggered({ name: null, matched: false, provider: 'slack' })} />,
    );
    expect(
      screen.getByRole('img', { name: 'Started by a Slack account through pr-review' }),
    ).toBeInTheDocument();
  });

  it('names an unmatched sender with no name and no provider as a sender', () => {
    renderWithProviders(<StarterMark row={triggered({ name: null, matched: false })} />);
    expect(
      screen.getByRole('img', { name: 'Started by an outside account through pr-review' }),
    ).toBeInTheDocument();
  });

  it('names the person when no trigger started the run', () => {
    renderWithProviders(<StarterMark row={row} />);
    expect(screen.getByLabelText('Started by Dana Lee')).toBeInTheDocument();
  });

  it('is an image a keyboard can reach for its tooltip', () => {
    renderWithProviders(<StarterMark row={row} />);
    expect(screen.getByRole('img', { name: 'Started by Dana Lee' })).toHaveAttribute(
      'tabindex',
      '0',
    );
  });
});
