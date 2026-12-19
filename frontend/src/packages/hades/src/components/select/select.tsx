'use client';

/** @tier 1 — A single choice, with the committed value independent of keyboard focus. */
import * as React from 'react';
import { cva } from 'class-variance-authority';
import { cn, revealListItem } from '../../utils';
import { useFormField } from '../form-field';
import { Icon, type IconName } from '../icon';
import { InlineToken } from '../inline-token';
import { Popover, PopoverContent, PopoverTrigger } from '../popover';

export interface SelectOption {
  value: string;
  label: string;
  description?: string;
  icon?: IconName;
  /** Adjacent options with the same group share a heading. */
  group?: string;
  disabled?: boolean;
  keywords?: readonly string[];
}

const triggerStyles = cva(
  'inline-flex min-w-0 max-w-full items-center gap-2 rounded-md border border-transparent px-2.5 text-left text-sm font-medium cursor-pointer enabled:hover:bg-accent-subtle enabled:hover:text-accent data-[state=open]:bg-accent-subtle data-[state=open]:text-accent focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent disabled:opacity-40 disabled:cursor-not-allowed aria-invalid:border-status-error aria-invalid:outline-status-error forced-colors:border-current',
  {
    variants: {
      variant: {
        filled: 'bg-foreground/5 text-foreground justify-between w-full',
        borderless:
          'text-accent max-sm:bg-foreground/5 max-sm:text-foreground max-sm:w-full max-sm:justify-between',
      },
      compact: { true: 'min-h-8 py-1 px-2 text-xs gap-1', false: 'min-h-11 sm:min-h-9 py-1.5' },
      mono: { true: 'font-mono' },
    },
    defaultVariants: { variant: 'filled', compact: false },
  },
);

export interface SelectTriggerProps extends Omit<
  React.ButtonHTMLAttributes<HTMLButtonElement>,
  'className'
> {
  variant?: 'filled' | 'borderless';
  compact?: boolean | undefined;
  mono?: boolean | undefined;
}

/** Also anchors specialised pickers that supply their own catalog or suggestions. */
export const SelectTrigger = React.forwardRef<HTMLButtonElement, SelectTriggerProps>(
  ({ children, variant, compact, mono, ...props }, ref) => (
    <button
      {...props}
      type="button"
      ref={ref}
      data-slot="select-trigger"
      className={cn(
        triggerStyles({ variant, compact, mono }),
        compact &&
          variant === 'borderless' &&
          'max-sm:w-auto max-sm:bg-transparent max-sm:text-accent',
      )}
    >
      <span className="flex min-w-0 items-center gap-2 [overflow-wrap:anywhere]">{children}</span>
      <Icon
        name={
          props['aria-expanded'] === true || props['aria-expanded'] === 'true'
            ? 'chevron-up'
            : 'chevron-down'
        }
        size={compact ? '2xs' : 'sm'}
        color="accent"
        label=""
        shrink={false}
      />
    </button>
  ),
);
SelectTrigger.displayName = 'SelectTrigger';

export interface SelectProps extends Pick<
  SelectTriggerProps,
  | 'id'
  | 'disabled'
  | 'mono'
  | 'compact'
  | 'variant'
  | 'aria-label'
  | 'aria-describedby'
  | 'aria-labelledby'
> {
  options: readonly SelectOption[];
  value: string;
  onValueChange: (value: string) => void;
  placeholder?: string | undefined;
  /** Show search even for a short list. Long lists are searchable automatically. */
  searchPlaceholder?: string | undefined;
  hasError?: boolean;
  /** Used by InlineSelect for a word in a sentence. */
  inline?: boolean;
}

export const Select = React.forwardRef<HTMLButtonElement, SelectProps>(
  (
    {
      options,
      value,
      onValueChange,
      placeholder = 'Choose…',
      searchPlaceholder,
      variant = 'filled',
      compact,
      mono,
      disabled,
      inline,
      hasError,
      id,
      ...labels
    },
    ref,
  ) => {
    const [open, setOpen] = React.useState(false);
    const field = useFormField();
    const trigger = React.useRef<HTMLButtonElement>(null);
    React.useImperativeHandle(ref, () => trigger.current!);
    const selected = options.find((o) => o.value === value);
    if (disabled && open) setOpen(false);
    const label = selected?.label ?? (inline ? placeholder : value || placeholder);
    const fieldLabel = labels['aria-label'] ?? field?.label;
    const invalid = hasError ?? field?.hasError;
    const description = React.useId();
    const search = searchPlaceholder || (options.length >= 8 ? 'Search options…' : undefined);
    const triggerProps = {
      ...labels,
      id: id ?? field?.id,
      'aria-describedby': [
        description,
        labels['aria-describedby'],
        field?.hasHint && field.hintId,
        field?.hasError && field.errorId,
      ]
        .filter(Boolean)
        .join(' '),
      'aria-invalid': invalid,
      disabled,
      mono,
      ref: trigger,
      title: label,
      onKeyDown: (e: React.KeyboardEvent<HTMLButtonElement>) => {
        if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
          e.preventDefault();
          setOpen(true);
        }
      },
    };
    return (
      <Popover open={open && !disabled} onOpenChange={setOpen}>
        <PopoverTrigger asChild>
          {inline ? (
            <InlineToken
              {...triggerProps}
              open={open}
              invalid={invalid}
              tone={selected ? 'foreground' : 'subtle'}
            >
              {label}
            </InlineToken>
          ) : (
            <SelectTrigger {...triggerProps} variant={variant} compact={compact}>
              {label}
            </SelectTrigger>
          )}
        </PopoverTrigger>
        <span id={description} hidden>
          {label}
          {field?.required ? ' (required)' : ''}
        </span>
        <PopoverContent
          variant="select"
          collisionPadding={12}
          aria-label={fieldLabel || 'Choose an option'}
          aria-labelledby={labels['aria-labelledby']}
          align={variant === 'borderless' ? 'end' : 'start'}
          className={cn(
            'group/select max-w-[calc(100vw-1.5rem)] min-w-0',
            search
              ? 'w-[max(19rem,var(--radix-popover-trigger-width))]'
              : compact || inline
                ? 'w-max min-w-32'
                : 'w-[max(14.25rem,var(--radix-popover-trigger-width))]',
            !compact && !inline && 'max-sm:w-[var(--radix-popover-trigger-width)]',
          )}
          onKeyDown={(e) => {
            if (e.key === 'Tab') {
              // Return from the portal to the trigger before the browser advances focus.
              trigger.current?.focus({ preventScroll: true });
              setOpen(false);
            }
          }}
        >
          <Options
            options={options}
            value={value}
            mono={mono}
            searchPlaceholder={search}
            aria-label={fieldLabel}
            onValueChange={(next) => {
              setOpen(false);
              if (!disabled && next !== value) onValueChange(next);
            }}
          />
        </PopoverContent>
      </Popover>
    );
  },
);
Select.displayName = 'Select';

function Options({
  options,
  value,
  onValueChange,
  mono,
  searchPlaceholder: search,
  'aria-label': label,
}: SelectProps) {
  const listId = React.useId();
  const [query, setQuery] = React.useState('');
  const [cursor, setCursor] = React.useState<string | undefined>(value);
  const list = React.useRef<HTMLDivElement>(null);
  const prefix = React.useRef({ text: '', time: 0 });
  const filtered = React.useMemo(() => {
    const q = query.trim().toLowerCase();
    return q
      ? options.filter((o) =>
          [o.label, o.group, o.description, ...(o.keywords ?? [])].some((s) =>
            s?.toLowerCase().includes(q),
          ),
        )
      : options;
  }, [options, query]);
  const enabled = filtered.filter((o) => !o.disabled);
  const active = enabled.find((o) => o.value === cursor) ?? enabled[0];
  const activeId = active ? listId + '-' + filtered.indexOf(active) : undefined;

  // The search box retains focus while its active descendant moves. For a short
  // list use roving focus on the options themselves.
  const move = (o: SelectOption) => {
    setCursor(o.value);
    const item = document.getElementById(listId + '-' + filtered.indexOf(o));
    if (!search) item?.focus({ preventScroll: true });
    revealListItem(list.current, item);
  };
  React.useEffect(() => {
    const frame = requestAnimationFrame(() => {
      const panel = list.current;
      const item = panel?.querySelector<HTMLElement>('[aria-selected=true]');
      if (panel && item)
        panel.scrollTop = item.offsetTop - (panel.clientHeight - item.offsetHeight) / 2;
    });
    return () => cancelAnimationFrame(frame);
  }, []);

  function keyboard(e: React.KeyboardEvent) {
    if (e.nativeEvent.isComposing || e.altKey || e.metaKey || e.ctrlKey) return;
    const index = active ? enabled.indexOf(active) : -1;
    const now = Date.now();
    const previous = now - prefix.current.time < 600 ? prefix.current.text : '';
    let next: SelectOption | undefined;
    if (e.key === 'ArrowDown') next = enabled[index + 1] ?? enabled[0];
    else if (e.key === 'ArrowUp') next = enabled[index - 1] ?? enabled.at(-1);
    else if (!search && e.key === 'Home') next = enabled[0];
    else if (!search && e.key === 'End') next = enabled.at(-1);
    else if (e.key === 'Enter' || (!search && e.key === ' ' && !previous)) {
      e.preventDefault();
      if (active) onValueChange(active.value);
      return;
    } else if (!search && e.key.length === 1) {
      // Repeating one letter cycles through its matches. A space after a
      // prefix belongs to the name being typed, as in "No egress".
      const key = e.key.toLowerCase();
      const cycling = previous === key;
      const text = cycling ? key : previous + key;
      prefix.current = { text, time: now };
      const matches = (o: SelectOption) => o.label.toLowerCase().startsWith(text);
      next =
        (cycling ? enabled.slice(index + 1).find(matches) : undefined) ?? enabled.find(matches);
      e.preventDefault();
      if (next) move(next);
      return;
    } else return;
    prefix.current.text = '';
    e.preventDefault();
    if (next) move(next);
  }

  return (
    <div onKeyDown={keyboard}>
      {search && (
        <div className="mb-1 flex items-center gap-2 border-b border-border-subtle px-2.5 pb-1 focus-within:border-accent focus-within:border-b-2">
          <Icon name="search" size="sm" color="muted" label="" />
          <input
            type="text"
            role="combobox"
            aria-label={search}
            aria-expanded="true"
            aria-controls={listId}
            aria-activedescendant={activeId}
            aria-autocomplete="list"
            autoComplete="off"
            value={query}
            placeholder={search}
            className="h-9 min-w-0 flex-1 bg-transparent text-base text-foreground outline-none forced-colors:focus:outline-2 forced-colors:focus:-outline-offset-2 placeholder:text-muted md:text-sm"
            onChange={(e) => {
              setQuery(e.target.value);
              setCursor(undefined);
              if (list.current) list.current.scrollTop = 0;
            }}
          />
        </div>
      )}
      <div
        ref={list}
        className={cn(
          'relative overflow-y-auto overscroll-contain [scrollbar-width:thin]',
          search
            ? 'max-h-[min(18rem,calc(var(--radix-popover-content-available-height)-3.75rem))] group-data-[side=top]/select:h-[min(18rem,calc(var(--radix-popover-content-available-height)-3.75rem))]'
            : 'max-h-[min(17rem,calc(var(--radix-popover-content-available-height)-0.75rem))]',
        )}
      >
        <div
          id={listId}
          role="listbox"
          aria-label={label ? label + ' options' : 'Options'}
          tabIndex={!search && !active ? 0 : undefined}
        >
          {filtered.map((o, index) => (
            <React.Fragment key={o.value}>
              {o.group && o.group !== filtered[index - 1]?.group && (
                <div
                  aria-hidden
                  className="px-2.5 py-1.5 text-xs font-medium text-muted [overflow-wrap:anywhere]"
                >
                  {o.group}
                </div>
              )}
              <button
                id={listId + '-' + index}
                role="option"
                type="button"
                value={o.value}
                aria-selected={value === o.value}
                aria-disabled={o.disabled}
                aria-label={o.group ? o.label + ', ' + o.group : undefined}
                aria-describedby={
                  o.group && o.description ? listId + '-detail-' + index : undefined
                }
                data-active={active === o}
                tabIndex={!search && active === o ? 0 : -1}
                className="flex min-h-11 w-full cursor-pointer items-center gap-2.5 rounded-sm px-2.5 py-1.5 text-left text-sm text-foreground outline-none data-[active=true]:bg-accent-muted aria-disabled:cursor-not-allowed aria-disabled:opacity-50 sm:min-h-9 forced-colors:data-[active=true]:outline"
                onPointerMove={(e) => {
                  if (!o.disabled && e.pointerType === 'mouse' && o !== active) {
                    setCursor(o.value);
                    if (!search) e.currentTarget.focus({ preventScroll: true });
                  }
                }}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => {
                  if (!o.disabled) onValueChange(o.value);
                }}
              >
                {o.icon && (
                  <Icon
                    name={o.icon}
                    size="sm"
                    color={value === o.value ? 'accent' : 'muted'}
                    label=""
                  />
                )}
                <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">
                  <span
                    className={cn(
                      mono && 'font-mono',
                      value === o.value && 'font-medium text-accent',
                    )}
                  >
                    {o.label}
                  </span>
                  {o.description && (
                    <span id={listId + '-detail-' + index} className="block text-xs text-muted">
                      {o.description}
                    </span>
                  )}
                </span>
                {value === o.value && <Icon name="check" color="accent" size="sm" label="" />}
              </button>
            </React.Fragment>
          ))}
        </div>
        {!filtered.length && (
          <div role="status" className="px-2.5 py-3 text-sm text-muted">
            {query ? 'No matches. Try another search.' : 'No options available.'}
          </div>
        )}
      </div>
    </div>
  );
}
