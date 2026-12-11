/** @tier 3 — skills/bundles/[bundle]-scoped. The bundle page in each of its states, writing through the mocked BFF. */

import type { Meta, StoryObj } from '@storybook/react';
import { userEvent, within } from 'storybook/test';
import type { MockRequest } from '@runkora/storybook/mock-api';
import { toBrowse } from '../../../_types';
import {
  BUNDLE_AGENTS,
  bundleFixture,
  bundlesPage,
} from '../../../_components/bundle-story-fixtures';
import { MARKETPLACE_FIXTURES, skillsPage } from '../../../_components/skills-story-fixtures';
import { BundleDetail } from './bundle-detail';

type Story = StoryObj<typeof BundleDetail>;

const meta: Meta<typeof BundleDetail> = {
  title: 'Pages/Skills/Bundle',
  component: BundleDetail,
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: '/skills/bundles/code-review-kit' } },
  },
  decorators: [
    bundlesPage({
      'GET /api/skills': ({ url }: MockRequest) => ({
        data: skillsPage(toBrowse(Object.fromEntries(url.searchParams))),
      }),
    }),
  ],
  args: {
    initialBundle: bundleFixture('code-review-kit'),
    agents: BUNDLE_AGENTS.slice(0, 2),
    marketplaces: MARKETPLACE_FIXTURES,
  },
};
export default meta;

const click =
  (name: string | RegExp): Story['play'] =>
  async ({ canvasElement }) => {
    const body = within(canvasElement.ownerDocument.body);
    await userEvent.click((await body.findAllByRole('button', { name }))[0]!);
  };

export const Default: Story = {};

/** A row's Remove shows on hover or focus. Focus stands in for the pointer here. */
export const RemoveOnHover: Story = {
  play: async ({ canvasElement }) => {
    const remove = await within(canvasElement).findAllByRole('button', { name: /^Remove / });
    remove[1]!.focus();
  },
};

export const RemoveConfirm: Story = { play: click(/^Remove /) };

const codeReviewKit = bundleFixture('code-review-kit');

/** One skill left: Remove is disabled, and its tooltip points to Delete. */
export const LastSkill: Story = {
  args: { initialBundle: { ...codeReviewKit, skills: codeReviewKit.skills.slice(0, 1) } },
  play: async ({ canvasElement }) => {
    const remove = await within(canvasElement).findByRole('button', { name: /^Remove / });
    await userEvent.hover(remove.parentElement!);
  },
};

export const DeleteConfirm: Story = { play: click('Delete') };

/** Edit opens the bundle wizard with every step filled in. */
export const Edit: Story = { play: click('Edit') };

/** Declared as a SkillBundle in git: no Edit, Remove or Delete. */
export const ManagedInGit: Story = {
  args: { initialBundle: bundleFixture('office-documents'), agents: BUNDLE_AGENTS },
  parameters: {
    nextjs: { appDirectory: true, navigation: { pathname: '/skills/bundles/office-documents' } },
  },
};

/** No agent has it yet: removing a skill needs no confirm. */
export const Unassigned: Story = {
  args: { initialBundle: bundleFixture('design-studio'), agents: [] },
  parameters: {
    nextjs: { appDirectory: true, navigation: { pathname: '/skills/bundles/design-studio' } },
  },
};

/** Without skills:bundles:write: no Edit, Remove or Delete. */
export const ReadOnly: Story = { parameters: { readOnly: true } };
