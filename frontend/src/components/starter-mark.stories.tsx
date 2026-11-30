import type { Meta, StoryObj } from '@storybook/react';
import { TooltipProvider } from '@runkora/hades';
import { StarterMark } from './starter-mark';

/** Who started a run: a person's initials, or the icon of the trigger kind that did. */
const meta: Meta<typeof StarterMark> = {
  title: 'App/Molecules/StarterMark',
  component: StarterMark,
  tags: ['autodocs'],
  // The mark's tooltip needs the provider the dashboard layout supplies.
  decorators: [
    (Story) => (
      <TooltipProvider>
        <Story />
      </TooltipProvider>
    ),
  ],
};
export default meta;
type Story = StoryObj<typeof StarterMark>;

export const Person: Story = {
  args: { row: { createdBy: 'usr_dana', createdByName: 'Dana Lee', startedByTrigger: null } },
};

export const Trigger: Story = {
  args: {
    row: {
      createdBy: 'trg_nightly',
      createdByName: null,
      startedByTrigger: {
        triggerId: 'trg_nightly',
        triggerName: 'nightly dependency scan',
        triggerKind: 'scheduled',
      },
    },
  },
};

const fromWebhook = (sender: {
  name: string | null;
  matched: boolean;
  provider?: 'slack';
}): Story => ({
  args: {
    row: {
      createdBy: 'trg_pr_review',
      createdByName: null,
      startedByTrigger: {
        triggerId: 'trg_pr_review',
        triggerName: 'pr-review',
        triggerKind: 'webhook',
        sender,
      },
    },
  },
});

/** A trigger's sender matched to a person shows as that person. */
export const MatchedSender: Story = fromWebhook({ name: 'Dana Lee', matched: true });

/** An unmatched sender keeps the trigger's mark; the tooltip names the outside account. */
export const UnrecognizedSender: Story = fromWebhook({ name: 'dana-example', matched: false });

/** An unmatched Slack sender reports no name; the tooltip names its provider. */
export const UnrecognizedSenderNoName: Story = fromWebhook({
  name: null,
  matched: false,
  provider: 'slack',
});
