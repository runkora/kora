import { describe, it, expect, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { Wizard } from './wizard';

type HintProps = { hint?: string; hintVariant?: 'error' | 'warning' };

function renderWizard(props: HintProps) {
  const ui = (p: HintProps) => (
    <Wizard open onClose={() => {}} icon="rocket" title="Demo" {...p}>
      <Wizard.Step>
        <button type="button">Content</button>
      </Wizard.Step>
    </Wizard>
  );
  const view = render(ui(props));
  return { rerender: (p: HintProps) => view.rerender(ui(p)) };
}

const slot = () => document.querySelector('[data-slot="wizard-hint"]');

describe('Wizard hint banner', () => {
  it('is closed with no alert when there is no hint', () => {
    renderWizard({});
    expect(slot()).toHaveAttribute('data-state', 'closed');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('shows the hint as an alert and opens', () => {
    renderWizard({ hint: 'Choose a user.' });
    expect(slot()).toHaveAttribute('data-state', 'open');
    expect(screen.getByRole('alert')).toHaveTextContent('Choose a user.');
  });

  it('opens when a hint appears and closes when it clears', () => {
    const { rerender } = renderWizard({});
    rerender({ hint: 'Add a name to continue.' });
    expect(slot()).toHaveAttribute('data-state', 'open');
    expect(screen.getByRole('alert')).toHaveTextContent('Add a name to continue.');
    rerender({});
    expect(slot()).toHaveAttribute('data-state', 'closed');
  });

  it('follows a hint change without closing', () => {
    const { rerender } = renderWizard({ hint: 'First.' });
    rerender({ hint: 'Second.', hintVariant: 'warning' });
    expect(slot()).toHaveAttribute('data-state', 'open');
    expect(screen.getByRole('alert')).toHaveTextContent('Second.');
  });
});

describe('Wizard.Success', () => {
  const rail = (
    <Wizard.Rail
      label="Create"
      steps={[{ id: 'a', title: 'A', sub: 'First' }]}
      current={0}
      maxVisited={0}
      onGoTo={() => {}}
    />
  );
  const footer = <Wizard.Footer step={0} totalSteps={1} onNext={() => {}} />;

  it('renders the title, description, children and actions', () => {
    render(
      <Wizard open onClose={() => {}} icon="rocket" title="Demo">
        <Wizard.Success
          title="Thing created"
          description="It is ready."
          actions={<button type="button">Done</button>}
        >
          <p>Extra body</p>
        </Wizard.Success>
      </Wizard>,
    );
    expect(screen.getByRole('heading', { name: 'Thing created' })).toBeInTheDocument();
    expect(screen.getByText('It is ready.')).toBeInTheDocument();
    expect(screen.getByText('Extra body')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Done' })).toBeInTheDocument();
    expect(document.querySelector('[data-slot="wizard-success"]')).not.toBeNull();
  });

  it('focuses the title on mount without adding it to the tab order', () => {
    render(
      <Wizard open onClose={() => {}} icon="rocket" title="Demo">
        <Wizard.Success
          title="Thing created"
          description="It is ready."
          actions={<button type="button">Done</button>}
        >
          <p>Secret body</p>
        </Wizard.Success>
      </Wizard>,
    );
    const heading = screen.getByRole('heading', { name: 'Thing created' });
    expect(document.activeElement).toBe(heading);
    expect(heading).toHaveAttribute('tabindex', '-1');
  });

  it('focuses the title again each time it mounts, not on re-render', () => {
    const ui = (mode: 'step' | 'a' | 'a2') =>
      mode === 'step' ? (
        <Wizard open onClose={() => {}} icon="rocket" title="Demo">
          <Wizard.Step>
            <button type="button">Content</button>
          </Wizard.Step>
        </Wizard>
      ) : (
        <Wizard open onClose={() => {}} icon="rocket" title="Demo">
          <Wizard.Success
            title="Done"
            actions={<button type="button">Again</button>}
            description={mode === 'a2' ? 'changed' : undefined}
          />
        </Wizard>
      );
    const view = render(ui('step'));
    view.rerender(ui('a'));
    expect(document.activeElement).toBe(screen.getByRole('heading', { name: 'Done' }));
    screen.getByRole('button', { name: 'Again' }).focus();
    view.rerender(ui('a2'));
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Again' }));
    view.rerender(ui('step'));
    view.rerender(ui('a'));
    expect(document.activeElement).toBe(screen.getByRole('heading', { name: 'Done' }));
  });

  it('hides the rail and footer as a direct child', () => {
    render(
      <Wizard open onClose={() => {}} icon="rocket" title="Demo" rail={rail} footer={footer}>
        <Wizard.Success title="Done" actions={<button type="button">Close</button>} />
      </Wizard>,
    );
    expect(screen.getByRole('heading', { name: 'Done' })).toBeInTheDocument();
    expect(document.querySelector('[data-slot="wizard-rail"]')).toBeNull();
    expect(document.querySelector('[data-slot="wizard-footer"]')).toBeNull();
  });

  it('freezes the progress bar at its last non-full-page value', () => {
    const ui = (done: boolean) => (
      <Wizard
        open
        onClose={() => {}}
        icon="rocket"
        title="Demo"
        rail={rail}
        footer={<Wizard.Footer step={done ? 3 : 1} totalSteps={4} onNext={() => {}} />}
      >
        {done ? (
          <Wizard.Success title="Done" actions={null} />
        ) : (
          <Wizard.Step>
            <p>Body</p>
          </Wizard.Step>
        )}
      </Wizard>
    );
    const view = render(ui(false));
    const bar = () => screen.getByRole('progressbar', { name: 'Wizard progress' });
    expect(bar()).toHaveAttribute('aria-valuenow', '50');
    view.rerender(ui(true));
    // Without the freeze this would follow the footer to step 3 of 4 and read 100.
    expect(bar()).toHaveAttribute('aria-valuenow', '50');
  });

  it('renders the default icon when icon is omitted', () => {
    const iconHtml = (explicit: boolean) => {
      const { unmount } = render(
        <Wizard open onClose={() => {}} icon="rocket" title="Demo">
          {explicit ? (
            <Wizard.Success title="Done" icon="check-circle" actions={null} />
          ) : (
            <Wizard.Success title="Done" actions={null} />
          )}
        </Wizard>,
      );
      const html = document.querySelector(
        '[data-slot="wizard-success"] [data-slot="icon"]',
      )?.outerHTML;
      unmount();
      return html;
    };
    const defaulted = iconHtml(false);
    expect(defaulted).toBeDefined();
    expect(defaulted).toBe(iconHtml(true));
  });

  it('renders no description element when description is omitted', () => {
    render(
      <Wizard open onClose={() => {}} icon="rocket" title="Demo">
        <Wizard.Success title="Done" actions={null} />
      </Wizard>,
    );
    const success = document.querySelector('[data-slot="wizard-success"]');
    expect(screen.getByRole('heading', { name: 'Done' })).toBeInTheDocument();
    expect(success?.querySelectorAll('p')).toHaveLength(0);
  });

  it('keeps hiding the rail and footer for a plain fullPage Wizard.Step', () => {
    render(
      <Wizard open onClose={() => {}} icon="rocket" title="Demo" rail={rail} footer={footer}>
        <Wizard.Step fullPage>
          <p>Pick a kind</p>
        </Wizard.Step>
      </Wizard>,
    );
    expect(screen.getByText('Pick a kind')).toBeInTheDocument();
    expect(document.querySelector('[data-slot="wizard-rail"]')).toBeNull();
    expect(document.querySelector('[data-slot="wizard-footer"]')).toBeNull();
  });
});

describe('Wizard header navigation', () => {
  it('keeps step navigation in the header until the success screen', () => {
    const onGoTo = vi.fn();
    const ui = (done: boolean) => (
      <Wizard
        open
        title="Create"
        icon="key"
        onClose={() => {}}
        rail={
          <Wizard.Rail
            placement="header"
            label="Steps"
            steps={[
              { id: 'details', title: 'Details', sub: '' },
              { id: 'access', title: 'Access', sub: '' },
              { id: 'review', title: 'Review', sub: '' },
            ]}
            current={1}
            maxVisited={1}
            onGoTo={onGoTo}
          />
        }
      >
        {done ? <Wizard.Success title="Created" actions={null} /> : <Wizard.Step>Body</Wizard.Step>}
      </Wizard>
    );
    const view = render(ui(false));
    expect(screen.getByRole('dialog', { name: 'Create' })).toHaveAccessibleDescription(
      'Step 2 of 3. Access',
    );
    const header = screen.getByRole('navigation', { name: 'Steps' });
    expect(header.closest('[data-slot="wizard-header"]')).not.toBeNull();
    expect(document.querySelector('[data-slot="wizard-rail"]')).toBeNull();
    expect(within(header).getByRole('button', { name: 'Access' })).toHaveAttribute(
      'aria-current',
      'step',
    );
    expect(within(header).getByRole('button', { name: 'Review' })).toBeDisabled();
    fireEvent.click(within(header).getByRole('button', { name: 'Details' }));
    expect(onGoTo).toHaveBeenCalledWith(0);
    view.rerender(ui(true));
    expect(screen.getByRole('dialog')).not.toHaveAccessibleDescription('Step 2 of 3. Access');
    expect(screen.queryByRole('navigation', { name: 'Steps' })).toBeNull();
  });
});

describe('Wizard.ReviewCard', () => {
  it('lets custom content own its spacing while keeping standard rows padded', () => {
    const card = (withRows: boolean) => (
      <Wizard.ReviewCard
        icon="key"
        title="Key"
        {...(withRows ? { rows: [{ label: 'Name', value: 'CI' }] } : {})}
      >
        <button type="button">Inspect</button>
      </Wizard.ReviewCard>
    );
    const view = render(card(false));
    const body = () => document.querySelector('[data-slot="wizard-review-card"]')!.lastElementChild;
    expect(body()).toHaveClass('p-0');
    expect(screen.getByRole('button', { name: 'Inspect' })).toBeVisible();
    view.rerender(card(true));
    expect(body()).toHaveClass('pb-3');
    expect(screen.getByText('CI')).toBeVisible();
  });
});
