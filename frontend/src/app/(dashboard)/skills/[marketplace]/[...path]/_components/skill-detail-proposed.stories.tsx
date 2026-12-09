/** @tier 3 — skills/[marketplace]/[...path]-scoped. Proposed: the skill page in each bundle state, at 1440 and at 940 wide. */

import type { Meta, StoryObj } from '@storybook/react';
import { dashboardPage } from '@runkora/storybook/dashboard-frame';
import type { MockRequest } from '@runkora/storybook/mock-api';
import {
  BUNDLES,
  SKILL_CATALOG,
  bundleSkills,
  bundlesFor,
  keyOf,
  manyBundles,
} from '../../../_components/skill-bundles-proposed-fixtures';
import type { SkillBundle } from '../../../_components/skill-bundles-proposed-fixtures';
import {
  MARKETPLACE_FIXTURES,
  pdfFile,
  pdfSkill,
} from '../../../_components/skills-story-fixtures';
import { SkillDetailProposed } from './skill-detail-proposed';

type Props = React.ComponentProps<typeof SkillDetailProposed>;

const PDF = keyOf(pdfSkill());

/** The bundles with the skill in `holders` alone, split into those that hold it and those it could join. */
const withPdfIn = (holders: string[], bundles: SkillBundle[] = BUNDLES) =>
  bundlesFor(
    PDF,
    bundles.map((b) => {
      const rest = b.skills.filter((s) => keyOf(s) !== PDF);
      return {
        ...b,
        skills: holders.includes(b.slug) ? [...rest, ...bundleSkills(['pdf'])] : rest,
      };
    }),
  );

/** The pdf SKILL.md with eight more sections, long enough to clamp at any width. */
const LONG_SKILL_MD = `${pdfSkill().content}
${Array.from(
  { length: 8 },
  (_, i) => `
## Recipe ${i + 1}: ${['Rotate pages', 'Add a watermark', 'Encrypt a file', 'Extract images', 'Crop margins', 'Merge bookmarks', 'Split by size', 'Compress scans'][i]}

Open the source with \`PdfReader\`, change each page, and write the result with \`PdfWriter\`. Keep the original until the output has been checked.

\`\`\`python
from pypdf import PdfReader, PdfWriter

reader = PdfReader("in.pdf")
writer = PdfWriter()
for page in reader.pages:
    writer.add_page(page)
writer.write("out.pdf")
\`\`\`
`,
).join('')}`;

const STATES: Record<string, Partial<Props>> = {
  inBundles: withPdfIn(['code-review-kit', 'engineering-basics']),
  inManyBundles: withPdfIn(
    [
      'office-documents',
      'engineering-basics',
      'design-studio',
      'code-review-kit',
      'platform-review',
      'payments-onboarding',
    ],
    manyBundles(12),
  ),
  inNoBundle: withPdfIn([]),
  /** The picker over three bundles: the one declared in git is listed but disabled. */
  addToBundleOpen: { ...withPdfIn(['engineering-basics']), addToBundle: {} },
  /** In a bundle declared in git. */
  gitBundle: withPdfIn(['office-documents', 'engineering-basics']),
  filesTab: { ...withPdfIn(['engineering-basics']), initialTab: 'files' },
  longSkill: {
    ...withPdfIn(['engineering-basics']),
    skill: pdfSkill({ content: LONG_SKILL_MD }),
  },
};

const meta: Meta<Props> = {
  title: 'Pages/Skills/Detail (proposed)',
  component: SkillDetailProposed,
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
    catalog: SKILL_CATALOG,
  },
  decorators: [
    dashboardPage({
      'GET /api/skills/file': ({ url }: MockRequest) => pdfFile(url.searchParams.get('file') ?? ''),
      'PUT /api/preferences': {},
    }),
  ],
};
export default meta;
type Story = StoryObj<Props>;

const at = (state: keyof typeof STATES, width: 'w1440' | 'w940'): Story => ({
  args: STATES[state],
  globals: { viewport: { value: width, isRotated: false } },
});

export const InBundles = at('inBundles', 'w1440');
export const InBundles940 = at('inBundles', 'w940');
export const InManyBundles = at('inManyBundles', 'w1440');
export const InManyBundles940 = at('inManyBundles', 'w940');
export const InNoBundle = at('inNoBundle', 'w1440');
export const InNoBundle940 = at('inNoBundle', 'w940');
export const AddToBundleOpen = at('addToBundleOpen', 'w1440');
export const AddToBundleOpen940 = at('addToBundleOpen', 'w940');
export const GitBundle = at('gitBundle', 'w1440');
export const GitBundle940 = at('gitBundle', 'w940');
export const FilesTab = at('filesTab', 'w1440');
export const FilesTab940 = at('filesTab', 'w940');
export const LongSkill = at('longSkill', 'w1440');
export const LongSkill940 = at('longSkill', 'w940');
