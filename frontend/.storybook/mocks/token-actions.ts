// Storybook never issues or changes a credential.
import type { CreatePATRequest } from '@runkora/shared/api';

export async function createToken(request: CreatePATRequest) {
  return {
    ok: true,
    pat: {
      ...request,
      id: 'example',
      token: 'example-only-' + 'x'.repeat(960),
      expires_at: new Date(Date.now() + (request.expires_in_days ?? 90) * 86400000).toISOString(),
    },
  };
}
export async function revokeToken() {
  return { ok: true };
}
export async function updateTokenScopes() {
  return { ok: true };
}
