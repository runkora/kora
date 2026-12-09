'use client';

/** @tier 3 — skills-scoped. Proposed: the bundle wizard, in the Agent Builder's chrome. It creates a bundle, or
 * edits an existing one with every step filled in. */

import { useState } from 'react';
import { BuilderFrame } from '@runkora/components/builder-frame-proposed';
import {
  Button,
  Card,
  CardContent,
  CardHeader,
  FormField,
  Grid,
  Input,
  SectionHeading,
  Textarea,
  Wizard,
} from '@runkora/hades';
import type { SkillSummary } from '@runkora/shared/api';
import { BundleSkillLines } from './bundle-skill-row-proposed';
import { bundleSkills, keyOf } from './skill-bundles-proposed-fixtures';
import type { BundleSkill, SkillBundle } from './skill-bundles-proposed-fixtures';
import { SkillPicker } from './skill-picker-proposed';

const toSlug = (name: string) =>
  name
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9]+/g, '-');

/** Where a story opens the wizard. */
export interface NewBundleDraft {
  step?: number;
  name?: string;
  description?: string;
  skills?: BundleSkill[];
  initialQuery?: string;
  /** The catalog failed to load; a retry in the mockup loads it. */
  catalogFailed?: boolean;
}

/** The wizard opened on an existing bundle, at `step`. */
export const editDraft = (bundle: SkillBundle, step = 0): NewBundleDraft => ({
  step,
  name: bundle.name,
  description: bundle.description,
  skills: bundle.skills,
});

export function NewBundleWizard({
  catalog,
  draft = {},
  editing,
  onClose,
}: {
  catalog: SkillSummary[];
  draft?: NewBundleDraft;
  /** The bundle being edited. Its slug is fixed, and every step can be reached at once. */
  editing?: SkillBundle;
  onClose: () => void;
}) {
  const steps = [
    { id: 'details', title: 'Details', sub: 'Name and slug' },
    { id: 'skills', title: 'Skills', sub: 'From any Marketplace' },
    editing
      ? { id: 'review', title: 'Review & save', shortTitle: 'Review', sub: 'Check and save' }
      : { id: 'review', title: 'Review & create', shortTitle: 'Review', sub: 'Check and create' },
  ];
  const [step, setStep] = useState(draft.step ?? 0);
  const [maxVisited, setMaxVisited] = useState(editing ? steps.length - 1 : (draft.step ?? 0));
  const [name, setName] = useState(draft.name ?? '');
  const [description, setDescription] = useState(draft.description ?? '');
  const [skills, setSkills] = useState(draft.skills ?? []);
  const [failed, setFailed] = useState(draft.catalogFailed ?? false);
  // The slug follows the name until the user types their own.
  const [ownSlug, setOwnSlug] = useState<string | null>(null);
  const slug = editing?.slug ?? ownSlug ?? toSlug(name);

  const hint =
    step === 0 && !name.trim()
      ? 'Name the bundle.'
      : step === 1 && skills.length === 0
        ? 'Add at least one skill.'
        : undefined;
  const goTo = (i: number) => {
    setStep(i);
    setMaxVisited(Math.max(maxVisited, i));
  };

  return (
    <BuilderFrame
      icon="library"
      title={editing ? 'Edit bundle' : 'New bundle'}
      railLabel={editing ? 'Edit bundle' : 'Create bundle'}
      steps={steps}
      current={step}
      maxVisited={maxVisited}
      onGoTo={goTo}
      onClose={onClose}
      onBack={() => setStep(step - 1)}
      onNext={() => goTo(step + 1)}
      nextDisabled={!!hint}
      hint={hint}
      submitLabel={editing ? 'Save bundle' : 'Create bundle'}
      onSubmit={onClose}
    >
      {step === 0 && (
        <SectionHeading icon="library" title="Details">
          <Grid cols={2} gap="comfortable">
            <FormField label="Name" required>
              <Input
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="Report writing"
                maxLength={64}
              />
            </FormField>
            <FormField
              label="Slug"
              hint={editing ? 'Fixed once the bundle exists.' : 'Used in URLs and git.'}
            >
              <Input
                mono
                value={slug}
                disabled={!!editing}
                onChange={(e) => setOwnSlug(toSlug(e.target.value))}
                placeholder="report-writing"
                maxLength={64}
                aria-label="Slug"
              />
            </FormField>
          </Grid>
          <FormField label="Description (optional)">
            <Textarea
              rows={2}
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder="What agents with this bundle can do."
            />
          </FormField>
        </SectionHeading>
      )}
      {step === 1 && (
        <SectionHeading icon="scroll-text" title="Skills">
          {skills.length > 0 && (
            <Card>
              <CardContent flush>
                <BundleSkillLines
                  skills={skills}
                  onRemove={(s) => setSkills(skills.filter((x) => keyOf(x) !== keyOf(s)))}
                />
              </CardContent>
            </Card>
          )}
          <SkillPicker
            catalog={catalog}
            taken={skills.map(keyOf)}
            initialQuery={draft.initialQuery}
            onRetry={failed ? () => setFailed(false) : undefined}
            onAdd={(s) => setSkills([...skills, ...bundleSkills([s.name])])}
          />
        </SectionHeading>
      )}
      {step === 2 && (
        <SectionHeading icon="check-circle" title={steps[2]!.title}>
          <Wizard.ReviewStep>
            <Wizard.ReviewCard
              icon="library"
              title="Details"
              onEdit={() => setStep(0)}
              rows={[
                { label: 'Name', value: name },
                { label: 'Slug', value: slug, mono: true },
                ...(description ? [{ label: 'Description', value: description }] : []),
              ]}
            />
            <Card>
              <CardHeader
                compact
                divider
                leadingIcon="scroll-text"
                title="Skills"
                action={
                  <Button variant="ghost" size="xs" onClick={() => setStep(1)}>
                    Edit
                  </Button>
                }
              />
              <CardContent flush>
                <BundleSkillLines skills={skills} inset="cozy" />
              </CardContent>
            </Card>
          </Wizard.ReviewStep>
        </SectionHeading>
      )}
    </BuilderFrame>
  );
}
