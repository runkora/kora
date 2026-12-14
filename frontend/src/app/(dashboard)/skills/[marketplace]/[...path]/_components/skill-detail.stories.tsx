/** @tier 3 — skills/[marketplace]/[...path]-scoped. The skill page in each of its states, at 1440 and 940 wide,
 * loading files and writing bundles through the mocked BFF. */

import { loadSkillUsage } from './skill-usage-story-fixtures';
import { SkillUsage } from './skill-usage';
import type { Meta, StoryObj } from '@storybook/react';
import { userEvent, within } from 'storybook/test';
import type { MockRequest } from '@runkora/storybook/mock-api';
import { BUNDLE_FIXTURES, bundlesPage } from '../../../_components/bundle-story-fixtures';
import {
  MARKETPLACE_FIXTURES,
  pdfFile,
  pdfSkill,
} from '../../../_components/skills-story-fixtures';
import { SkillDetail } from './skill-detail';

const FAILING_FILE = 'scripts/fill_fillable_fields.py';

/** The pdf SKILL.md with eight more sections, long enough to clamp at any width. */
const LONG_SKILL_MD = `${pdfSkill().content}
${Array.from(
  { length: 8 },
  (_, i) => `
## Recipe ${i + 1}

Open the source with \`PdfReader\`, change each page, and write the result with \`PdfWriter\`.
`,
).join('')}`;

/** Many bundles, each holding pdf, for the "+N more" state. */
const MANY = Array.from({ length: 10 }, (_, i) => ({
  ...BUNDLE_FIXTURES[2]!,
  slug: `team-${i}`,
  name: `Team ${i + 1} basics`,
}));

const meta: Meta<typeof SkillDetail> = {
  title: 'Pages/Skills/Detail',
  component: SkillDetail,
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: '/skills/anthropic-skills/skills/pdf' } },
    viewport: {
      options: {
        w1440: { name: 'Desktop 1440', styles: { width: '1440px', height: '900px' } },
        w940: { name: 'Laptop 940', styles: { width: '940px', height: '900px' } },
      },
    },
  },
  args: {
    skill: pdfSkill(),
    marketplace: MARKETPLACE_FIXTURES[0],
    marketplaces: MARKETPLACE_FIXTURES,
    bundles: BUNDLE_FIXTURES,
  },
  decorators: [
    bundlesPage({
      'GET /api/skills/file': ({ url }: MockRequest) =>
        pdfFile(url.searchParams.get('file') ?? '', [FAILING_FILE]),
      'PUT /api/preferences': {},
    }),
  ],
};
export default meta;
type Story = StoryObj<typeof SkillDetail>;

const at940 = { viewport: { value: 'w940', isRotated: false } };

/** Opens a file in the visible tree; the hidden copy of the rail is out of the accessibility tree. */
async function openFile(canvasElement: HTMLElement, folder: string | null, file: RegExp) {
  const canvas = within(canvasElement);
  await userEvent.click(await canvas.findByRole('tab', { name: /Files/ }));
  if (folder)
    await userEvent.click(await canvas.findByRole('button', { name: `${folder} folder` }));
  await userEvent.click(await canvas.findByRole('button', { name: file }));
}

export const Default: Story = {};

export const Default940: Story = { globals: at940 };

export const InNoBundle: Story = { args: { bundles: BUNDLE_FIXTURES.slice(0, 2) } };

export const InManyBundles: Story = { args: { bundles: MANY } };

/** The picker lists the bundles without the skill; the one declared in git is disabled. */
export const AddToBundleOpen: Story = {
  play: async ({ canvasElement }) => {
    await userEvent.click(
      await within(canvasElement).findByRole('button', { name: 'Add to bundle' }),
    );
  },
};

/** Without skills:bundles:write: no Add to bundle. */
export const ReadOnly: Story = { parameters: { readOnly: true } };

export const BundlesUnavailable: Story = {
  args: { bundles: [], bundlesError: 'Could not load the bundles. Try again.' },
};

export const LongSkill: Story = { args: { skill: pdfSkill({ content: LONG_SKILL_MD }) } };

export const OnlySkillMd: Story = {
  args: { skill: pdfSkill({ files: [] }) },
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('tab', { name: /Files/ }));
  },
};

export const SelectedFile: Story = {
  play: async ({ canvasElement }) => {
    await openFile(canvasElement, 'scripts', /convert_pdf_to_images\.py/);
  },
};

export const SelectedMarkdownFile: Story = {
  play: async ({ canvasElement }) => {
    await openFile(canvasElement, null, /^forms\.md/);
  },
};

export const FileFailsToLoad: Story = {
  play: async ({ canvasElement }) => {
    await openFile(canvasElement, 'scripts', /fill_fillable_fields\.py/);
  },
};

export const Usage: Story = {
  render: (args) => <SkillDetail {...args} usage={<SkillUsage load={loadSkillUsage} />} />,
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('tab', { name: /Usage/ }));
  },
};
