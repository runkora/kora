import type { Meta, StoryObj } from '@storybook/react';
import { dashboardPage } from '@runkora/storybook/dashboard-frame';
import { EXPLAIN, EXPLAIN_EMPTY, EXPLAIN_FAILED } from './profile-mock-data';
import { MyAccess } from './my-access';
const meta: Meta<typeof MyAccess> = {
  title: 'Pages/Settings/My access',
  component: MyAccess,
  decorators: [dashboardPage({})],
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: '/settings/my-access' } },
  },
  args: { explain: { ok: true, data: EXPLAIN } },
};
export default meta;
type Story = StoryObj<typeof MyAccess>;
export const Default: Story = {};
export const Empty: Story = { args: { explain: { ok: true, data: EXPLAIN_EMPTY } } };
export const Unavailable: Story = { args: { explain: EXPLAIN_FAILED } };

export const RequestedPermission: Story = { args: { requestedScope: 'platform:roles:write' } };
