'use client';

/** @tier 3 — agents-scoped. Proposed: the builder's Skills step after Behaviour, in the builder's chrome. */

import { useState } from 'react';
import { SectionHeading, Stack, Wizard } from '@runkora/hades';
import type { SkillBundle } from '../../../skills/_components/skill-bundles-proposed-fixtures';
import { BUILDER_STEPS } from '../../_hooks/use-agent-builder';
import { AgentSkillsSection } from '../../[slug]/_components/agent-skills-section-proposed';

const SKILLS_STEP = { id: 'skills', title: 'Skills', sub: 'Skill bundles' };

const RAIL_STEPS = BUILDER_STEPS.map((s) => ({
  id: s.key,
  title: s.title,
  shortTitle: 'shortTitle' in s ? (s.shortTitle as string) : undefined,
  sub: s.sub,
}));

/** Skills sits after Behaviour, as the Configure modal's Skills section does. */
const STEPS = [...RAIL_STEPS.slice(0, 2), SKILLS_STEP, ...RAIL_STEPS.slice(2)];
const CURRENT = 2;

export function StepSkills({
  bundles,
  assigned,
  onChange,
}: {
  bundles: SkillBundle[];
  assigned: string[];
  onChange: (next: string[]) => void;
}) {
  return (
    <Stack gap="relaxed">
      <SectionHeading
        icon="library"
        title="Skills"
        description="Choose the skill bundles the agent launches with. You can change them later."
      />
      <AgentSkillsSection
        bundles={bundles}
        assigned={assigned}
        disabled={false}
        onChange={onChange}
      />
    </Stack>
  );
}

interface Props {
  bundles: SkillBundle[];
  assigned?: string[];
}

/** The builder open on the Skills step. Choosing no bundle is valid, so Next is always on. */
export function AgentBuilderSkillsProposed({ bundles, assigned: initial = [] }: Props) {
  const [assigned, setAssigned] = useState(initial);
  return (
    <Wizard
      open
      onClose={() => undefined}
      icon="zap"
      title="New agent"
      rail={
        <Wizard.Rail
          label="Create agent"
          steps={STEPS}
          current={CURRENT}
          maxVisited={CURRENT}
          onGoTo={() => undefined}
        />
      }
      footer={
        <Wizard.Footer
          step={CURRENT}
          totalSteps={STEPS.length}
          onBack={() => undefined}
          onNext={() => undefined}
        />
      }
    >
      <Wizard.Step>
        <StepSkills bundles={bundles} assigned={assigned} onChange={setAssigned} />
      </Wizard.Step>
    </Wizard>
  );
}
