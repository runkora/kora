/** @tier 3 — skills-scoped. The Skills overview in each of its states, fetching later pages through the mocked BFF. */

import type { Meta, StoryObj } from '@storybook/react';
import { expect, userEvent, within } from 'storybook/test';
import type { MockRequest } from '@runkora/storybook/mock-api';
import { BUNDLE_FIXTURES, bundlesPage } from './bundle-story-fixtures';
import { PreferencesProvider } from '../../_preferences/preferences-context';
import { PREFERENCE_DEFAULTS } from '../../_preferences/preferences.schema';
import { toBrowse } from '../_types';
import { SkillsShell } from './skills-shell';
import { skillsPage, STORY_FAVOURITES, storyOverview } from './skills-story-fixtures';

const UNAVAILABLE = 'This Marketplace could not be loaded. Try again later.';

const meta: Meta<typeof SkillsShell> = {
  title: 'Pages/Skills/Overview',
  component: SkillsShell,
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: '/skills' } },
  },
  decorators: [
    // The user's favourites, as the preferences document would return them.
    (Story) => (
      <PreferencesProvider
        initialPreferences={{
          ...PREFERENCE_DEFAULTS,
          skills: { favouriteSkills: STORY_FAVOURITES },
        }}
      >
        <Story />
      </PreferencesProvider>
    ),
    bundlesPage({
      'GET /api/skills': ({ url }: MockRequest) => {
        const query = Object.fromEntries(url.searchParams);
        // The BFF reads the stored favourites; the story stores these.
        return { data: skillsPage(toBrowse(query), STORY_FAVOURITES) };
      },
      'PUT /api/preferences': {},
    }),
  ],
  args: {
    initialOverview: storyOverview(),
    initialError: null,
    initialBundles: BUNDLE_FIXTURES,
    initialBundlesError: null,
  },
};
export default meta;
type Story = StoryObj<typeof SkillsShell>;

/** The page at `/skills?tab=bundles`, which opens the Bundles tab. */
const BUNDLES_TAB = {
  nextjs: { appDirectory: true, navigation: { pathname: '/skills', query: { tab: 'bundles' } } },
};

export const AllMarketplaces: Story = {};

/** Office documents is declared in git: its row carries the managed-in-git badge with its repository. */
export const Bundles: Story = {
  parameters: BUNDLES_TAB,
  play: async ({ canvasElement }) => {
    await expect(
      await within(canvasElement).findByText('Managed by github.com/example-org/kora-config'),
    ).toBeVisible();
  },
};

export const BundlesEmpty: Story = { parameters: BUNDLES_TAB, args: { initialBundles: [] } };

/** Without skills:bundles:write: no New bundle. */
export const BundlesReadOnly: Story = { parameters: { ...BUNDLES_TAB, readOnly: true } };

export const BundlesUnavailable: Story = {
  parameters: BUNDLES_TAB,
  args: {
    initialBundles: [],
    initialBundlesError: { status: 500, message: 'Could not load the bundles. Try again.' },
  },
};

const openWizard: Story['play'] = async ({ canvasElement }) => {
  const body = within(canvasElement.ownerDocument.body);
  await userEvent.click(await body.findByRole('button', { name: 'New bundle' }));
  await userEvent.type(await body.findByPlaceholderText('Report writing'), 'Report writing');
};

/** The slug follows the name until it is edited. */
export const NewBundleDetails: Story = { parameters: BUNDLES_TAB, play: openWizard };

/** The chosen skills sit above the catalog, which leaves them out. */
export const NewBundleSkills: Story = {
  parameters: BUNDLES_TAB,
  play: async (ctx) => {
    await openWizard!(ctx);
    const body = within(ctx.canvasElement.ownerDocument.body);
    await userEvent.click(body.getByRole('button', { name: /Continue/ }));
    await userEvent.type(await body.findByPlaceholderText('Search skills'), 'document');
    await userEvent.click(await body.findByRole('button', { name: 'Add PDF Processing Guide' }));
    await userEvent.click(await body.findByRole('button', { name: /^Add DOCX/ }));
  },
};

export const NewBundleReview: Story = {
  parameters: BUNDLES_TAB,
  play: async (ctx) => {
    await NewBundleSkills.play!(ctx);
    const body = within(ctx.canvasElement.ownerDocument.body);
    await userEvent.click(body.getByRole('button', { name: /Continue/ }));
  },
};

export const OneMarketplace: Story = {
  args: { initialOverview: storyOverview({ marketplace: 'anthropic-skills' }) },
};

export const ListView: Story = {
  args: { initialOverview: storyOverview({ marketplace: 'anthropic-skills' }) },
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'List view' }));
  },
};

export const Favourites: Story = {
  args: { initialOverview: storyOverview({ favourites: true }, STORY_FAVOURITES) },
};

export const NoSearchMatches: Story = {
  args: { initialOverview: storyOverview({ search: 'nothing-matches' }) },
};

export const SomeMarketplacesUnavailable: Story = {
  args: {
    initialOverview: {
      ...storyOverview(),
      failures: [{ marketplace: 'mattpocock-skills', message: UNAVAILABLE }],
    },
  },
};

export const UnavailableMarketplace: Story = {
  args: {
    initialOverview: {
      ...storyOverview({ marketplace: 'anthropic-skills' }),
      skills: [],
      total: 0,
    },
    initialError: { status: 502, message: UNAVAILABLE },
  },
};

export const NoMarketplaces: Story = {
  args: { initialOverview: { ...storyOverview(), marketplaces: [], skills: [], total: 0 } },
};
