import type { Meta, StoryObj } from '@storybook/react';
import { dashboardPage } from '@runkora/storybook/dashboard-frame';
import { PreferencesPage } from './preferences-page';
const meta: Meta<typeof PreferencesPage> = {
  title: 'Pages/Settings/Preferences',
  component: PreferencesPage,
  decorators: [
    dashboardPage({ 'PUT /api/preferences': () => new Response(null, { status: 204 }) }),
  ],
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: '/settings/preferences' } },
  },
};
export default meta;
export const Default: StoryObj<typeof PreferencesPage> = {};
