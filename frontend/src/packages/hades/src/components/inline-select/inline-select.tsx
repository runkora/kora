'use client';

/** @tier 1 — A single choice embedded in a sentence. */

import { Select, type SelectOption, type SelectProps } from '../select';

/** A short choice that reads as a word within a sentence. */
export type InlineSelectOption = Pick<SelectOption, 'value' | 'label'>;
export interface InlineSelectProps extends Pick<
  SelectProps,
  'value' | 'onValueChange' | 'placeholder' | 'mono' | 'disabled'
> {
  options: readonly InlineSelectOption[];
  'aria-label': string;
}

/**
 * Use a short value that reads as part of the surrounding sentence.
 * ```tsx
 * <InlineSelect aria-label="Operation" options={operations} value={operation} onValueChange={setOperation} />
 * ```
 */
export function InlineSelect({ placeholder = 'Choose', ...props }: InlineSelectProps) {
  return <Select {...props} placeholder={placeholder} inline />;
}
InlineSelect.displayName = 'InlineSelect';
