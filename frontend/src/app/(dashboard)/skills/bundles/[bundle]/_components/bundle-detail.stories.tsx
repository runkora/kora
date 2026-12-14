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

import { isPeriod } from '../../../../agents/_lib/spend';
import { invocationOptions } from '../../../_components/usage-types';
import {
  workload,
  names,
  agentNames,
  slug,
  skillPath,
  type Scenario,
} from './bundle-usage-story-fixtures';

type Story = StoryObj<typeof BundleDetail>;

type Mode = Scenario | 'loading' | 'error' | 'denied';

function usageResponse(mode: Mode = 'empty') {
  return ({ url }: MockRequest) => {
    if (mode === 'loading') return new Promise<never>(() => {});
    if (mode === 'error' || mode === 'denied')
      return new Response(null, { status: mode === 'denied' ? 403 : 500 });
    const params = url.searchParams;
    const period = params.get('period') ?? '';
    const calls = params.getAll('calls');
    return {
      data: workload(isPeriod(period) ? period : '30d', mode, {
        page: Number(params.get('page')),
        query: params.get('q') ?? '',
        sort: params.get('sort') === 'calls' ? 'calls' : 'at',
        dir: params.get('dir') === 'asc' ? 'asc' : 'desc',
        agents: params.getAll('agent'),
        skills: params.getAll('skill'),
        invocations: invocationOptions.filter((_, i) =>
          calls.includes(['none', 'one', 'multiple', 'repeated'][i]!),
        ),
      }),
    };
  };
}

const meta: Meta<typeof BundleDetail> = {
  title: 'Pages/Skills/Bundle',
  component: BundleDetail,
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: '/skills/bundles/code-review-kit' } },
  },
  decorators: [
    (Story, context) =>
      bundlesPage({
        'GET /api/agents/runs/skill-usage': usageResponse(context.parameters.usageMode),
        'GET /api/skills': ({ url }: MockRequest) => ({
          data: skillsPage(toBrowse(Object.fromEntries(url.searchParams))),
        }),
      })(Story, context),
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

const source = bundleFixture('code-review-kit');
const bundle = {
  ...source,
  id: 'product-definition',
  slug: 'product-definition',
  name: 'Product definition',
  description: 'Define requirements, assess journey impact and specify acceptance criteria.',
  agentCount: agentNames.length,
  skills: names.map((title, i) => {
    const skill = source.skills[i % source.skills.length]!;
    const path = skillPath(title);
    return {
      ...skill,
      marketplace: 'runkora-skills',
      repository: 'runkora/skills',
      path,
      skill: {
        ...skill.skill!,
        name: slug(title),
        marketplace: 'runkora-skills',
        path,
        title,
        description: [
          'Write testable acceptance criteria.',
          'Identify requirements and dependencies.',
          'Assess which steps in a customer journey would change.',
          'Summarise options and trade-offs.',
          'Group user stories by journey step.',
          'Identify risks and propose mitigations.',
          'Check release criteria and outstanding blockers.',
          'Map dependencies between teams and services.',
          'Check the proposed scope against the objective.',
          'Review accessibility requirements.',
          'Derive test scenarios from acceptance criteria.',
          'Identify who needs to review a change.',
        ][i]!,
      },
    };
  }),
};

const usage = (mode: Mode = 'regular'): Story => ({
  parameters: {
    readOnly: true,
    usageMode: mode,
    nextjs: { appDirectory: true, navigation: { pathname: '/skills/bundles/product-definition' } },
  },
  args: {
    initialBundle: bundle,
    agents: agentNames.map((name) => ({ name, slug: slug(name), state: 'active' })),
    runHref: ({ id }) =>
      './iframe.html?' +
      new URLSearchParams({
        id: 'pages-skills-bundle-run--detail',
        viewMode: 'story',
        run: id,
        scenario: mode,
      }),
  },
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('tab', { name: 'Usage' }));
  },
});
export const Usage = usage();
export const Empty = usage('empty');
export const SingleRun = usage('single');
export const Outlier = usage('outlier');
export const Loading = usage('loading');
export const LoadError = usage('error');
export const NoPermission = usage('denied');
