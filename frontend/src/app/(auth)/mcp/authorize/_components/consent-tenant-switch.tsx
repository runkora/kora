/** @tier 3 — mcp-authorize-scoped. Promote to src/components/ if a second feature needs this. */
'use client';

import { useState } from 'react';
import { Popover, PopoverContent, PopoverTrigger, SelectTrigger } from '@runkora/hades';
import { TenantList, useTenantSwitch } from '@runkora/components';
import type { TenantOption } from '@runkora/server/auth-config';

export interface ConsentTenantSwitchProps {
  tenants: TenantOption[];
  /** Starts the switch; a rejection shows the list's error line. */
  onSelect: (tenantId: string) => Promise<void> | void;
}

/** The consent row's Switch control. It opens the tenant list beside the row. */
export function ConsentTenantSwitch({ tenants, onSelect }: ConsentTenantSwitchProps) {
  const [open, setOpen] = useState(false);
  const { switching, failed, start, clearError } = useTenantSwitch(onSelect);
  const activeName = tenants.find((t) => t.active)?.displayName ?? 'this tenant';

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        if (next) clearError();
        setOpen(next);
      }}
    >
      <PopoverTrigger asChild>
        <SelectTrigger variant="borderless" compact aria-label={`Switch tenant from ${activeName}`}>
          Switch
        </SelectTrigger>
      </PopoverTrigger>
      <PopoverContent variant="select" collisionPadding={12} align="end">
        <TenantList
          tenants={tenants}
          switching={switching}
          failed={failed}
          onPick={(t) => (t.active ? setOpen(false) : start(t.id))}
        />
      </PopoverContent>
    </Popover>
  );
}
