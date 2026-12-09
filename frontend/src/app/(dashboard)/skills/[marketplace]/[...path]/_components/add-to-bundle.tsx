'use client';

/** @tier 3 — skills/[marketplace]/[...path]-scoped. A searchable list of the bundles the skill is not in, with New
 * bundle pinned below it. A bundle declared in git changes only in git, so it is listed but disabled. */

import { useState } from 'react';
import {
  Button,
  Combobox,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
  Icon,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Separator,
  Stack,
  Text,
} from '@runkora/hades';
import { isDeclared, type BundleRow } from '../../../_types';

/** The value of the New bundle item; a bundle slug never holds a space. */
const NEW_BUNDLE = 'new bundle';

/** The Combobox's own match: the slug or name contains the search, ignoring case. */
const matches = (b: BundleRow, query: string) => {
  const q = query.trim().toLowerCase();
  return [b.slug, b.name].some((v) => v.toLowerCase().includes(q));
};

interface Props {
  candidates: BundleRow[];
  onAdd: (bundle: BundleRow) => void;
  onNew: () => void;
  disabled?: boolean;
  /** The trigger's look: the filled primary action in the header, ghost as the Bundles card's text action. */
  variant: 'default' | 'ghost';
  label?: string;
}

export function AddToBundle({
  candidates,
  onAdd,
  onNew,
  disabled,
  variant,
  label = 'Add to bundle',
}: Props) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const close = () => {
    setOpen(false);
    setQuery('');
  };

  return (
    <Popover open={open} onOpenChange={(next) => (next ? setOpen(true) : close())}>
      <PopoverTrigger asChild>
        <Button variant={variant} size="sm" disabled={disabled}>
          <Icon name="plus" size="xs" />
          {label}
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end">
        <Combobox label="Search bundles">
          <ComboboxInput placeholder="Search bundles" value={query} onValueChange={setQuery} />
          <ComboboxList label="Bundles">
            {candidates.map((b) => (
              <ComboboxItem
                key={b.slug}
                value={b.slug}
                keywords={[b.name]}
                disabled={isDeclared(b)}
                onSelect={() => {
                  close();
                  onAdd(b);
                }}
              >
                <Stack direction="horizontal" align="center" gap="snug" grow minWidth="none">
                  <Stack grow minWidth="none">
                    <Text as="span" size="supporting" truncate>
                      {b.name}
                    </Text>
                  </Stack>
                  {isDeclared(b) && (
                    <Text as="span" size="micro" color="subtle">
                      Managed in git
                    </Text>
                  )}
                </Stack>
              </ComboboxItem>
            ))}
            {!candidates.some((b) => matches(b, query)) && (
              <Stack paddingInline="snug" paddingBlock="snug">
                <Text size="caption" color="subtle">
                  {candidates.length ? 'No bundles match.' : 'The skill is in every bundle.'}
                </Text>
              </Stack>
            )}
            <Separator />
            {/* Always listed, whatever the search. */}
            <ComboboxItem
              value={NEW_BUNDLE}
              forceMount
              onSelect={() => {
                close();
                onNew();
              }}
            >
              <Icon name="plus" size="xs" color="muted" label="" />
              <Text as="span" size="supporting">
                New bundle…
              </Text>
            </ComboboxItem>
          </ComboboxList>
        </Combobox>
      </PopoverContent>
    </Popover>
  );
}
