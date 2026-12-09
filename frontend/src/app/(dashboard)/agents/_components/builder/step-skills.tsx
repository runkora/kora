'use client';

/** @tier 3 — agents-scoped. The builder's Skills step after Behaviour: the bundles the agent's runs start with.
 * Choosing no bundle is valid. */

import { SectionHeading, Stack } from '@runkora/hades';
import { useHasScope } from '../../../_components/permissions-provider';
import { useAgentBuilderContext } from '../../_context/agent-builder-context';
import { BUNDLES_WRITE_SCOPE } from '../../../skills/_types';
import { AgentSkillsSection } from '../agent-skills-section';

export function StepSkills() {
  const { fields, setField, catalogues } = useAgentBuilderContext();
  const canCreate = useHasScope(BUNDLES_WRITE_SCOPE);
  const loading = catalogues.status.bundles === 'loading';

  return (
    <Stack gap="relaxed">
      <SectionHeading
        icon="library"
        title="Skills"
        description="Bundles this agent's runs start with."
      />
      <AgentSkillsSection
        bundles={loading ? null : catalogues.bundles}
        error={catalogues.errors.bundles}
        assigned={fields.bundles}
        readOnly={false}
        canCreate={canCreate}
        onChange={(next) => setField('bundles', next)}
      />
    </Stack>
  );
}
