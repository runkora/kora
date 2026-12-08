'use client';

/** @tier 3 — agents/[slug]-scoped. Proposed: the Configure modal with a Skills section in its rail. */

import { useState } from 'react';
import {
  Badge,
  Button,
  Heading,
  Icon,
  Modal,
  ModalFooter,
  ModalHeader,
  Separator,
  Stack,
  StatusDot,
  Text,
  Wizard,
} from '@runkora/hades';
import type { SkillBundle } from '../../../skills/_components/skill-bundles-proposed-fixtures';
import { CONFIG_SECTIONS, ConfigurationRail } from './configuration-rail';
import type { ConfigurationSection } from './configuration-rail';
import { AgentSkillsSection } from './agent-skills-section-proposed';

const SKILLS: ConfigurationSection = {
  id: 'skills',
  title: 'Skills',
  sub: 'Skill bundles',
  icon: 'library',
};

/** Skills sits after Behaviour: both shape what the agent knows before Tools say what it may call. */
const SECTIONS = [...CONFIG_SECTIONS.slice(0, 2), SKILLS, ...CONFIG_SECTIONS.slice(2)];

interface Props {
  agentName: string;
  bundles: SkillBundle[];
  assigned: string[];
  readOnly?: boolean;
}

export function AgentConfigureSkillsProposed({
  agentName,
  bundles,
  assigned: initial,
  readOnly = false,
}: Props) {
  const [assigned, setAssigned] = useState(initial);
  const dirty = !readOnly && assigned !== initial;
  return (
    <Modal open onClose={() => undefined} size="builder">
      <ModalHeader
        title="Configuration"
        description={agentName}
        titleAccessory={
          readOnly ? (
            <Badge variant="reserved" size="sm" shape="pill">
              <Icon name="lock" size="2xs" label="" />
              Read-only
            </Badge>
          ) : dirty ? (
            <Stack direction="horizontal" align="center" gap="snug">
              <StatusDot size="sm" status="degraded" pulse />
              <Text as="span" size="caption" color="muted">
                Unsaved changes
              </Text>
            </Stack>
          ) : undefined
        }
        borderless={false}
      />
      <Stack direction={{ base: 'vertical', lg: 'horizontal' }} grow overflow="hidden" gap="none">
        <ConfigurationRail
          label="Configuration"
          sections={SECTIONS}
          current="skills"
          onSelect={() => undefined}
        />
        <Wizard.Step>
          <Stack gap="snug">
            <Heading variant="subsection">Skills</Heading>
            <Text size="supporting" color="muted">
              The skill bundles this agent launches with. A skill in more than one bundle reaches
              the run once.
            </Text>
          </Stack>
          <AgentSkillsSection
            bundles={bundles}
            assigned={assigned}
            disabled={readOnly}
            onChange={setAssigned}
          />
        </Wizard.Step>
      </Stack>
      <Separator />
      <ModalFooter justify="between">
        <Stack direction="horizontal" align="center" gap="snug">
          {dirty && (
            <Text as="span" size="caption" color="subtle">
              New runs get the change. Runs already started keep the skills they began with.
            </Text>
          )}
        </Stack>
        <Stack direction="horizontal" align="center" gap="snug">
          {!readOnly && (
            <>
              <Button
                variant="secondary"
                size="sm"
                disabled={!dirty}
                onClick={() => setAssigned(initial)}
              >
                Discard
              </Button>
              <Button size="sm" disabled={!dirty}>
                Save changes
              </Button>
            </>
          )}
          <Button variant="outline" size="sm">
            Close
          </Button>
        </Stack>
      </ModalFooter>
    </Modal>
  );
}
