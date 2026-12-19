/** @tier 2 — Review permission changes on grants, roles and personal API keys. */
import { Stack, Text } from '@runkora/hades';
import { ScopeChipList } from './scope-chip-list';

interface ScopeReviewProps {
  scopes: string[];
  editing: boolean;
  added: string[];
  removed: string[];
}

export function ScopeReview({ scopes, editing, added, removed }: ScopeReviewProps) {
  return (
    <Stack paddingBlock="snug" gap="snug">
      {editing && added.length > 0 && (
        <>
          <Text size="caption" weight="emphasis">
            Added
          </Text>
          <ScopeChipList scopes={added} max={8} />
        </>
      )}
      {removed.length > 0 && (
        <>
          <Text size="caption" weight="emphasis">
            Removed
          </Text>
          <ScopeChipList scopes={removed} max={8} />
        </>
      )}
      {editing && (
        <Text size="caption" weight="emphasis">
          After saving
        </Text>
      )}
      <ScopeChipList scopes={scopes} max={8} />
    </Stack>
  );
}
