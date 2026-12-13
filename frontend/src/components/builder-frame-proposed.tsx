'use client';

/** @tier 2 — kora builder chrome: the step rail and the Back, Continue and Create footer. Used by: agents, skills. */

import { Wizard } from '@runkora/hades';
import type { IconName, WizardRailStep } from '@runkora/hades';

interface Props {
  icon: IconName;
  title: string;
  /** Eyebrow above the step rail, such as "Create agent". */
  railLabel: string;
  steps: WizardRailStep[];
  current: number;
  /** Highest step reached; the rail only links back to steps up to it. */
  maxVisited: number;
  onGoTo: (index: number) => void;
  onClose: () => void;
  onBack: () => void;
  onNext: () => void;
  nextDisabled?: boolean;
  /** Says why Continue is off. */
  hint?: string;
  /** Label of the last step's primary button. */
  submitLabel: string;
  onSubmit: () => void;
  children: React.ReactNode;
}

/** A builder open on one step, laid out as the Agent Builder is. */
export function BuilderFrame({
  icon,
  title,
  railLabel,
  steps,
  current,
  maxVisited,
  onGoTo,
  onClose,
  onBack,
  onNext,
  nextDisabled,
  hint,
  submitLabel,
  onSubmit,
  children,
}: Props) {
  const isLast = current === steps.length - 1;
  return (
    <Wizard
      open
      onClose={onClose}
      icon={icon}
      title={title}
      hint={hint}
      rail={
        <Wizard.Rail
          label={railLabel}
          steps={steps}
          current={current}
          maxVisited={maxVisited}
          onGoTo={onGoTo}
        />
      }
      footer={
        <Wizard.Footer
          step={current}
          totalSteps={steps.length}
          onBack={current > 0 ? onBack : undefined}
          onNext={onNext}
          nextDisabled={nextDisabled}
          onSubmit={isLast ? onSubmit : undefined}
          submitLabel={submitLabel}
        />
      }
    >
      <Wizard.Step>{children}</Wizard.Step>
    </Wizard>
  );
}
