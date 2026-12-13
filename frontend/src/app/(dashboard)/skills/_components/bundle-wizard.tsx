'use client';

/** @tier 3 — skills-scoped. The bundle wizard in the Agent Builder's chrome: Details, Skills, then Review. It creates
 * a bundle, or edits one with every step open. */

import { useCallback, useState } from 'react';
import {
  Button,
  Card,
  CardContent,
  CardHeader,
  DataTable,
  FormField,
  Grid,
  Input,
  SectionHeading,
  Textarea,
  Wizard,
} from '@runkora/hades';
import type { BundleSkill, Marketplace, SkillBundle, SkillSummary } from '@runkora/shared/api';
import { useSaveBundle } from '../_hooks/use-save-bundle';
import {
  MAX_BUNDLE_SLUG,
  isBundleSlug,
  skillKey,
  slugFromName,
  slugText,
  toBundleSkill,
} from '../_types';
import { BundleSkillLines, SkillCountTitle, bundleSkillColumns } from './bundle-skill-row';
import { SkillPicker } from './skill-picker';

/** skills-service's limits on a bundle. */
const MAX_NAME = 100;
const MAX_DESCRIPTION = 500;
const MAX_SKILLS = 50;

interface Props {
  marketplaces: Marketplace[];
  /** The bundle to edit. Its slug is fixed, and every step can be reached at once. */
  editing?: SkillBundle;
  /** The skills a new bundle starts with. */
  initialSkills?: BundleSkill[];
  onClose: () => void;
  onSaved: (bundle: SkillBundle) => void;
}

export function BundleWizard({
  marketplaces,
  editing,
  initialSkills = [],
  onClose,
  onSaved,
}: Props) {
  const steps = [
    { id: 'details', title: 'Details', sub: 'Name and slug' },
    { id: 'skills', title: 'Skills', sub: 'From any Marketplace' },
    editing
      ? { id: 'review', title: 'Review & save', shortTitle: 'Review', sub: 'Check and save' }
      : { id: 'review', title: 'Review & create', shortTitle: 'Review', sub: 'Check and create' },
  ];
  const last = steps.length - 1;
  const [step, setStep] = useState(0);
  const [maxVisited, setMaxVisited] = useState(editing ? last : 0);
  const [name, setName] = useState(editing?.name ?? '');
  const [description, setDescription] = useState(editing?.description ?? '');
  const [skills, setSkills] = useState(editing?.skills ?? initialSkills);
  // The slug follows the name until the user types their own.
  const [ownSlug, setOwnSlug] = useState<string | null>(null);
  const slug = editing?.slug ?? ownSlug ?? slugFromName(name);
  const { pending, error, save } = useSaveBundle();

  const add = useCallback(
    (s: SkillSummary) =>
      setSkills((prev) => {
        const next = [...prev, toBundleSkill(s, marketplaces)];
        if (!editing) return next;
        // Re-adding an original skill restores its position. The API appends only new refs.
        const order = new Map(editing.skills.map((ref, i) => [skillKey(ref), i]));
        return next.sort(
          (a, b) => (order.get(skillKey(a)) ?? MAX_SKILLS) - (order.get(skillKey(b)) ?? MAX_SKILLS),
        );
      }),
    [editing, marketplaces],
  );

  const detailsHint = !name.trim()
    ? 'Name the bundle.'
    : !isBundleSlug(slug)
      ? 'The slug takes lowercase letters, digits and hyphens, and starts and ends with a letter or digit.'
      : undefined;
  const skillsHint =
    skills.length === 0
      ? 'Add at least one skill.'
      : skills.length > MAX_SKILLS
        ? `A bundle holds at most ${MAX_SKILLS} skills.`
        : undefined;
  // Review shows the first step's problem, since edit mode reaches it directly, or the save's failure.
  const blocked = step === 0 ? detailsHint : step === 1 ? skillsHint : (detailsHint ?? skillsHint);
  const hint = blocked ?? error ?? undefined;

  const goTo = (i: number) => {
    setStep(i);
    setMaxVisited((v) => Math.max(v, i));
  };
  const submit = async () => {
    const saved = await save({ slug, name, description, skills }, editing);
    if (saved) onSaved(saved);
  };

  return (
    <Wizard
      open
      onClose={onClose}
      icon="library"
      title={editing ? 'Edit bundle' : 'New bundle'}
      hint={hint}
      hintVariant={blocked ? 'warning' : 'error'}
      rail={
        <Wizard.Rail
          label={editing ? 'Edit bundle' : 'Create bundle'}
          steps={steps}
          current={step}
          maxVisited={maxVisited}
          onGoTo={goTo}
        />
      }
      footer={
        <Wizard.Footer
          step={step}
          totalSteps={steps.length}
          onBack={step > 0 ? () => setStep(step - 1) : undefined}
          onNext={() => goTo(step + 1)}
          nextDisabled={!!blocked}
          onSubmit={step === last ? () => void submit() : undefined}
          submitLabel={editing ? 'Save bundle' : 'Create bundle'}
          pending={pending}
          pendingLabel={editing ? 'Saving…' : 'Creating…'}
        />
      }
    >
      <Wizard.Step>
        {step === 0 && (
          <SectionHeading icon="library" title="Details">
            <Grid cols={2} gap="comfortable">
              <FormField label="Name" required>
                <Input
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder="Report writing"
                  maxLength={MAX_NAME}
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
                  onChange={(e) => setOwnSlug(slugText(e.target.value))}
                  placeholder="report-writing"
                  maxLength={MAX_BUNDLE_SLUG}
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
                maxLength={MAX_DESCRIPTION}
              />
            </FormField>
          </SectionHeading>
        )}
        {step === 1 && (
          <SectionHeading icon="scroll-text" title="Skills">
            {skills.length > 0 && (
              <DataTable
                data={skills}
                columns={bundleSkillColumns((s) =>
                  setSkills(skills.filter((x) => skillKey(x) !== skillKey(s))),
                )}
                getRowKey={skillKey}
                toolbarTitle={<SkillCountTitle count={skills.length} />}
                hideHeader
                columnToggle={false}
                noun="skills"
              />
            )}
            <SkillPicker marketplaces={marketplaces} taken={skills.map(skillKey)} onAdd={add} />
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
                  { label: 'Name', value: name.trim() },
                  { label: 'Slug', value: slug, mono: true },
                  ...(description.trim()
                    ? [{ label: 'Description', value: description.trim() }]
                    : []),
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
                  <BundleSkillLines skills={skills} />
                </CardContent>
              </Card>
            </Wizard.ReviewStep>
          </SectionHeading>
        )}
      </Wizard.Step>
    </Wizard>
  );
}
