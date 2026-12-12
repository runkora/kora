import type { Meta, StoryObj } from '@storybook/react';
import { MarketplaceBadge } from './marketplace-badge';

/**
 * MarketplaceBadge
 *
 * The Marketplace a skill comes from, as a pill. The skills pages name it by its repository; the
 * run page names it by its slug, the one name the run record carries.
 */
const meta: Meta<typeof MarketplaceBadge> = {
  title: 'App/Atoms/MarketplaceBadge',
  component: MarketplaceBadge,
  tags: ['autodocs'],
  parameters: { layout: 'padded' },
};
export default meta;
type Story = StoryObj<typeof MarketplaceBadge>;

export const Repository: Story = { args: { name: 'anthropics/skills' } };

export const Slug: Story = { args: { name: 'team-skills' } };
