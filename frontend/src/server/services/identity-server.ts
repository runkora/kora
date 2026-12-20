import 'server-only';
import { identityBatches } from './identity-batches';

import { ApiError, koraClient } from '@runkora/server/client';
import type { ListPATsResponse, PAT } from '@runkora/shared/api';

// ── Result types ──────────────────────────────────────────────────────────────

export type ListPATsResult =
  { ok: true; tokens: PAT[] } | { ok: false; status: number; message: string };

// ── Helpers ───────────────────────────────────────────────────────────────────

function fromApiError(err: unknown): { ok: false; status: number; message: string } {
  if (err instanceof ApiError) {
    return { ok: false, status: err.status, message: err.message };
  }
  return {
    ok: false,
    status: 502,
    message: 'Unexpected error communicating with identity service',
  };
}

// ── Service functions ─────────────────────────────────────────────────────────

export async function listPATsFromIdentity(accessToken: string): Promise<ListPATsResult> {
  try {
    const data = await koraClient.get<ListPATsResponse>('/identity/tokens', {
      Authorization: `Bearer ${accessToken}`,
    });
    return { ok: true, tokens: data?.tokens ?? [] };
  } catch (err) {
    return fromApiError(err);
  }
}

// ── Principal display names ───────────────────────────────────────────────────

interface IdentityUserNameEntry {
  id: string;
  display_name: string;
}

interface IdentityUserNamesResponse {
  users: IdentityUserNameEntry[];
}

/**
 * Resolves principal ids to human-readable names via the identity service.
 * Ids that are not tenant users (service principals, webhook sources) simply
 * get no entry — callers fall back to the raw principal. Best-effort: any
 * upstream failure returns an empty map rather than failing the caller.
 */
export async function resolveUserDisplayNames(
  accessToken: string,
  principalIds: string[],
): Promise<Map<string, string>> {
  const names = new Map<string, string>();
  // The names endpoint accepts known IDs without directory read access.
  try {
    const responses = identityBatches(principalIds, (batch) =>
      koraClient.get<IdentityUserNamesResponse>(`/identity/users/names?ids=${batch}`, {
        Authorization: `Bearer ${accessToken}`,
      }),
    );
    for await (const data of responses) {
      for (const u of data?.users ?? []) {
        if (u.display_name) names.set(u.id, u.display_name);
      }
    }
    return names;
  } catch {
    return names;
  }
}
