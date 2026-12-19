import type { Meta, StoryObj } from '@storybook/react';
import { dashboardPage } from '@runkora/storybook/dashboard-frame';
import { PERSON } from './profile-mock-data';
import { ProfilePage } from './profile-page';
const meta: Meta<typeof ProfilePage> = {
  title: 'Pages/Settings/Profile',
  component: ProfilePage,
  decorators: [dashboardPage({})],
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: '/profile' } },
  },
  args: { ...PERSON, tenants: [{ id: PERSON.tenantId, displayName: 'Engineering', active: true }] },
};
export default meta;
type Story = StoryObj<typeof ProfilePage>;
export const Default: Story = {};
export const MultipleOrganisations: Story = {
  args: {
    tenants: [
      { id: PERSON.tenantId, displayName: 'Engineering', active: true },
      { id: 'second', displayName: 'Support', active: false },
    ],
  },
};
