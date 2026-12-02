import { describe, expect, it } from 'vitest';
import { renderHook } from '@testing-library/react';
import type { DeliveryRow } from '../_types';
import { useSenderPeople } from './use-sender-people';

const from = (userId: string, name: string) =>
  ({ sender: { name, matched: true, userId } }) as DeliveryRow;

describe('useSenderPeople', () => {
  it('offers each matched person once, and never the viewer, who has From me', () => {
    const deliveries = [
      from('usr_2', 'Sam Ito'),
      from('usr_1', 'Dana Lee'),
      from('usr_2', 'Sam Ito'),
    ];
    const { result } = renderHook(() => useSenderPeople(deliveries, 'usr_1'));
    expect(result.current).toEqual([{ id: 'usr_2', name: 'Sam Ito' }]);
  });
});
