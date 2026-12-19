'use client';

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

export function InlineSelect({ placeholder = 'Choose', ...props }: InlineSelectProps) {
  return <Select {...props} placeholder={placeholder} inline />;
}
InlineSelect.displayName = 'InlineSelect';
