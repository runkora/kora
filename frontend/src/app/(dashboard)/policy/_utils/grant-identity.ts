import type {
  PATAttributionEntry,
  PATGrantAttribution,
} from '@runkora/server/services/tokens-server';
import { agentNameFromPrincipalId } from '@runkora/utils';
import type { Grant } from '../_types';

export interface GrantIdentity {
  primary: string; // display name for HUMAN, agent name for AGENT, else the principal ID
  email?: string; // email for HUMAN
  ownerId?: string;
  ownerName?: string; // PAT owner display name
  ownerEmail?: string; // PAT owner email
  rawId?: string; // principal_id, shown when primary is a resolved name
}

/** The trigger source behind a `trigger-source:<id>` principal. */
export interface GrantSource {
  name: string;
  /** The Integration that owns the source. */
  integration?: string;
}

/** The prefix of a webhook source's principal id. */
export const SOURCE_PRINCIPAL_PREFIX = 'trigger-source:';

export function resolveGrantIdentity(
  grant: Grant,
  patAttribution: Record<string, PATGrantAttribution>,
  userAttribution: Record<string, PATAttributionEntry>,
  sources: Record<string, GrantSource> = {},
): GrantIdentity {
  if (grant.principal_type === 'SERVICE') {
    const source = sources[grant.principal_id];
    if (source) return { primary: source.name, rawId: grant.principal_id };
  }
  if (grant.principal_type === 'HUMAN') {
    const u = userAttribution[grant.principal_id];
    if (u) {
      return {
        primary: u.display_name || u.email || grant.principal_id,
        email: u.display_name ? u.email || undefined : undefined,
        rawId: grant.principal_id,
      };
    }
    return { primary: grant.principal_id };
  }
  if (grant.principal_type === 'PAT') {
    const pat = patAttribution[grant.principal_id];
    const owner = pat?.owner;
    return {
      primary: pat?.pat_name ?? grant.principal_id,
      ownerId: owner?.id,
      ownerName: owner ? owner.display_name || owner.email : undefined,
      ownerEmail: owner?.display_name ? owner.email : undefined,
      rawId: grant.principal_id,
    };
  }
  if (grant.principal_type === 'AGENT') {
    const name = agentNameFromPrincipalId(grant.principal_id);
    if (name) return { primary: name, rawId: grant.principal_id };
  }
  return { primary: grant.principal_id };
}
