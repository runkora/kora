'use client';

/**
 * @tier 3 — triggers-scoped. Who caused a delivery, as a "From" cell or fact. It follows the run
 * rows' starter mark: the matched person's name with their avatar, else the outside account's
 * name. The outside id is never shown.
 */

import { Avatar, Stack, Text } from '@runkora/hades';
import { deliveryFrom } from '../_types';
import type { DeliveryRow } from '../_types';

export function DeliveryFrom({ delivery }: { delivery: Pick<DeliveryRow, 'sender'> }) {
  const label = deliveryFrom(delivery);
  if (label === null) return null;
  const person = delivery.sender?.matched ?? false;
  return (
    <Stack direction="horizontal" align="center" gap="snug" minWidth="none">
      {person && <Avatar name={label} size="2xs" />}
      <Text size="supporting" color={person ? undefined : 'muted'} truncate title={label}>
        {label}
      </Text>
    </Stack>
  );
}
